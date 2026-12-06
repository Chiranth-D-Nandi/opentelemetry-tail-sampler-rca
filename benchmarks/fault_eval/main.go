package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/tracepulse/tracepulse/internal/ingest"
	"github.com/tracepulse/tracepulse/internal/intern"
	"github.com/tracepulse/tracepulse/internal/model"
	"github.com/tracepulse/tracepulse/internal/rca"
	"github.com/tracepulse/tracepulse/internal/sampler"
	"github.com/tracepulse/tracepulse/internal/stats"
	"github.com/tracepulse/tracepulse/testbed"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
)

type ScenarioResult struct {
	Scenario             string  `json:"scenario"`
	ExpectedCulprit      string  `json:"expected_culprit"`
	PredictedTop1Culprit string  `json:"predicted_top1_culprit"`
	Top1Correct          bool    `json:"top1_correct"`
	AnomalyType          string  `json:"anomaly_type"`
	ConfidenceScore      float64 `json:"confidence_score"`
	FaultyTracesInjected int     `json:"faulty_traces_injected"`
	FaultyTracesRetained int     `json:"faulty_traces_retained"`
	FaultRecallPct       float64 `json:"fault_recall_pct"`
	Head5PctRecallPct    float64 `json:"head_5pct_recall_pct"`
}

type EvalSummary struct {
	Timestamp             string           `json:"timestamp"`
	Scenarios             []ScenarioResult `json:"scenarios"`
	OverallTop1Precision  float64          `json:"overall_top1_precision_pct"`
	OverallFaultRecallPct float64          `json:"overall_fault_recall_pct"`
	Head5PctRecallPct     float64          `json:"head_5pct_recall_pct"`
	TotalSpansEvaluated   uint64           `json:"total_spans_evaluated"`
	TotalSpansRetained    uint64           `json:"total_spans_retained"`
	StorageSavingsPct     float64          `json:"storage_savings_pct"`
}

func main() {
	reg := prometheus.NewRegistry()
	tbl := intern.NewTable()
	ring := ingest.NewRingBuffer(65536, ingest.PolicyShedHealthyFirst, 5*time.Millisecond)
	otlpRecv := ingest.NewOTLPReceiver(tbl, ring, ingest.NewMetrics(reg))
	tracker := stats.NewTracker()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	grpcSrv := grpc.NewServer()
	coltracepb.RegisterTraceServiceServer(grpcSrv, otlpRecv)
	go func() { _ = grpcSrv.Serve(lis) }()
	defer grpcSrv.GracefulStop()

	traceBuf := sampler.NewTraceBuffer(128*1024*1024, 300*time.Millisecond, 100*time.Millisecond)

	ctx := context.Background()
	mesh, err := testbed.NewMesh(ctx, lis.Addr().String())
	if err != nil {
		log.Fatalf("new mesh: %v", err)
	}
	defer mesh.FlushAndClose(ctx)

	stopIngest := make(chan struct{})
	go func() {
		for {
			sp, ok := ring.Pop(stopIngest)
			if !ok {
				return
			}
			traceBuf.Add(sp, time.Now())
		}
	}()
	defer close(stopIngest)

	rng := rand.New(rand.NewSource(1337))

	// Phase 1: Warm up healthy baseline (150 traces) so streaming HDR/EWMA/CUSUM learns normal latencies.
	rcaWarm := rca.NewIncidentAggregator(60*time.Second, tbl, tracker)
	smp := sampler.NewSampler(sampler.DefaultConfig(), tbl, tracker, rcaWarm, reg)
	mesh.SetScenario(testbed.ScenarioHealthy)
	for i := 0; i < 150; i++ {
		mesh.EmitTrace(ctx, rng, i%5 == 0)
	}
	mesh.FlushAndClose(ctx)

	// Re-create mesh for evaluation phase on the same endpoint.
	mesh, err = testbed.NewMesh(ctx, lis.Addr().String())
	if err != nil {
		log.Fatalf("re-create mesh: %v", err)
	}
	defer mesh.FlushAndClose(ctx)
	time.Sleep(250 * time.Millisecond)
	drainToSampler(traceBuf, smp, nil)

	type spec struct {
		sc      testbed.FaultScenario
		culprit string
		aiOnly  bool
	}
	scenarios := []spec{
		{testbed.ScenarioDBLatencySpike, "inventory-db", false},
		{testbed.ScenarioPaymentError, "payment-service", false},
		{testbed.ScenarioRetryStorm, "payment-service", false},
		{testbed.ScenarioCascadingTimeout, "inventory-db", false},
		{testbed.ScenarioGenAIPrefill, "ai-advisor", true},
	}

	var results []ScenarioResult
	var totalFaulty, totalRetained, totalHead5, top1Correct int

	for _, s := range scenarios {
		// Fresh RCA aggregator per fault scenario window to measure per-incident localization cleanly.
		scAgg := rca.NewIncidentAggregator(60*time.Second, tbl, tracker)
		scSmp := sampler.NewSampler(sampler.DefaultConfig(), tbl, tracker, scAgg, prometheus.NewRegistry())

		mesh.SetScenario(s.sc)
		faultySet := make(map[string]bool)

		// Mix 80 healthy background traces + 25 fault-window traces.
		for i := 0; i < 80; i++ {
			mesh.SetScenario(testbed.ScenarioHealthy)
			mesh.EmitTrace(ctx, rng, i%5 == 0)
		}
		mesh.SetScenario(s.sc)
		for i := 0; i < 25; i++ {
			tid, isFaulty := mesh.EmitTrace(ctx, rng, s.aiOnly)
			if isFaulty {
				faultySet[tid] = true
			}
		}

		// Wait for OTel SDK batcher + TraceBuffer root grace window.
		time.Sleep(450 * time.Millisecond)
		retainedFaulty := drainToSampler(traceBuf, scSmp, faultySet)

		// Compute naive 5% head-sampling baseline on identical faulty TraceIDs.
		head5 := 0
		for tid := range faultySet {
			if xxhash.Sum64String(tid)%100 < 5 {
				head5++
			}
		}

		incidents := scAgg.ActiveIncidents(time.Now())
		pred := ""
		aType := ""
		conf := 0.0
		if len(incidents) > 0 {
			pred = incidents[0].CulpritService
			aType = string(incidents[0].AnomalyType)
			conf = incidents[0].ConfidenceScore
		}
		ok := pred == s.culprit
		if ok {
			top1Correct++
		}

		recall := 0.0
		headRecall := 0.0
		if len(faultySet) > 0 {
			recall = float64(retainedFaulty) / float64(len(faultySet)) * 100.0
			headRecall = float64(head5) / float64(len(faultySet)) * 100.0
		}

		totalFaulty += len(faultySet)
		totalRetained += retainedFaulty
		totalHead5 += head5

		// Also feed into global sampler stats for overall storage savings.
		st := scSmp.Stats()
		_ = st

		results = append(results, ScenarioResult{
			Scenario:             string(s.sc),
			ExpectedCulprit:      s.culprit,
			PredictedTop1Culprit: pred,
			Top1Correct:          ok,
			AnomalyType:          aType,
			ConfidenceScore:      conf,
			FaultyTracesInjected: len(faultySet),
			FaultyTracesRetained: retainedFaulty,
			FaultRecallPct:       recall,
			Head5PctRecallPct:    headRecall,
		})
	}

	// Compute aggregate stats across a combined 500-trace mixed replay (90% healthy, 10% faulty).
	combAgg := rca.NewIncidentAggregator(60*time.Second, tbl, tracker)
	combSmp := sampler.NewSampler(sampler.DefaultConfig(), tbl, tracker, combAgg, prometheus.NewRegistry())
	for i := 0; i < 450; i++ {
		mesh.SetScenario(testbed.ScenarioHealthy)
		mesh.EmitTrace(ctx, rng, i%5 == 0)
	}
	mesh.SetScenario(testbed.ScenarioDBLatencySpike)
	for i := 0; i < 50; i++ {
		mesh.EmitTrace(ctx, rng, false)
	}
	time.Sleep(450 * time.Millisecond)
	drainToSampler(traceBuf, combSmp, nil)
	combStats := combSmp.Stats()

	summary := EvalSummary{
		Timestamp:             time.Now().UTC().Format(time.RFC3339),
		Scenarios:             results,
		OverallTop1Precision:  float64(top1Correct) / float64(len(scenarios)) * 100.0,
		OverallFaultRecallPct: float64(totalRetained) / float64(totalFaulty) * 100.0,
		Head5PctRecallPct:     float64(totalHead5) / float64(totalFaulty) * 100.0,
		TotalSpansEvaluated:   combStats.TotalSpansEvaluated,
		TotalSpansRetained:    combStats.TotalSpansRetained,
		StorageSavingsPct:     combStats.StorageSavingsPct,
	}

	out, _ := json.MarshalIndent(summary, "", "  ")
	fmt.Println(string(out))

	outPath := filepath.Join("benchmarks", "results", "fault_eval_results.json")
	_ = os.MkdirAll(filepath.Dir(outPath), 0o755)
	_ = os.WriteFile(outPath, out, 0o644)
}

func drainToSampler(tb *sampler.TraceBuffer, smp *sampler.Sampler, faultySet map[string]bool) int {
	ready := tb.DrainReady(time.Now().Add(10*time.Second), true)
	retainedFaulty := 0
	for _, entry := range ready {
		dec, _, _ := smp.EvaluateTrace(entry, time.Now())
		if faultySet != nil && len(entry.Spans) > 0 {
			tid := entry.Spans[0].TraceIDHex()
			if faultySet[tid] && dec != model.DecisionDropBaseline {
				retainedFaulty++
			}
		}
		for _, sp := range entry.Spans {
			model.ReleaseSpan(sp)
		}
	}
	return retainedFaulty
}
