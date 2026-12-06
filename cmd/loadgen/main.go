package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type LoadResult struct {
	TargetSpansPerSec int     `json:"target_spans_per_sec"`
	DurationSec       float64 `json:"duration_sec"`
	TotalSpansSent    uint64  `json:"total_spans_sent"`
	TotalSpansShed    uint64  `json:"total_spans_shed"`
	AchievedSPS       float64 `json:"achieved_sps"`
	LatencyP50Ms      float64 `json:"rpc_latency_p50_ms"`
	LatencyP95Ms      float64 `json:"rpc_latency_p95_ms"`
	LatencyP99Ms      float64 `json:"rpc_latency_p99_ms"`
	HeapAllocMB       float64 `json:"server_heap_alloc_mb"`
	SysMB             float64 `json:"server_sys_mb"`
	NumGC             uint32  `json:"server_num_gc"`
	PauseTotalMs      float64 `json:"server_gc_pause_total_ms"`
	StorageSavingsPct float64 `json:"storage_savings_pct"`
}

func main() {
	var (
		grpcAddr   = flag.String("grpc-addr", "localhost:4317", "TracePulse OTLP gRPC address")
		apiAddr    = flag.String("api-addr", "http://localhost:8080", "TracePulse HTTP API address")
		pprofAddr  = flag.String("pprof-addr", "http://localhost:6060", "TracePulse pprof address")
		targetSPS  = flag.Int("sps", 50000, "Target spans per second")
		duration   = flag.Duration("duration", 10*time.Second, "Load test duration")
		workers    = flag.Int("workers", 8, "Concurrent gRPC worker goroutines")
		batchSpans = flag.Int("batch-spans", 100, "Spans per OTLP Export request")
		captureProf = flag.String("capture-pprof-dir", "", "Directory to save cpu.pprof and heap.pprof")
		outJSON    = flag.String("out", "", "Write JSON result to file")
	)
	flag.Parse()

	conn, err := grpc.NewClient(*grpcAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatalf("grpc dial: %v", err)
	}
	defer conn.Close()
	client := coltracepb.NewTraceServiceClient(conn)

	// Start CPU profile capture in background if requested.
	var profWG sync.WaitGroup
	if *captureProf != "" {
		_ = os.MkdirAll(*captureProf, 0o755)
		profWG.Add(1)
		go func() {
			defer profWG.Done()
			sec := int(duration.Seconds())
			if sec < 3 {
				sec = 3
			}
			if sec > 8 {
				sec = 8
			}
			resp, err := http.Get(fmt.Sprintf("%s/debug/pprof/profile?seconds=%d", *pprofAddr, sec))
			if err == nil {
				b, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				_ = os.WriteFile(filepath.Join(*captureProf, "cpu.pprof"), b, 0o644)
			}
		}()
	}

	var sentSpans, shedSpans atomic.Uint64
	var latMu sync.Mutex
	latencies := make([]float64, 0, 4096)

	perWorkerSPS := float64(*targetSPS) / float64(*workers)
	batchesPerSec := perWorkerSPS / float64(*batchSpans)
	interval := time.Duration(float64(time.Second) / batchesPerSec)
	if interval < 100*time.Microsecond {
		interval = 100 * time.Microsecond
	}

	start := time.Now()
	stopAt := start.Add(*duration)
	var wg sync.WaitGroup

	for w := 0; w < *workers; w++ {
		wg.Add(1)
		go func(wid int) {
			defer wg.Done()
			req := buildBatchRequest(wid, *batchSpans)
			ticker := time.NewTicker(interval)
			defer ticker.Stop()

			var seq uint64
			for time.Now().Before(stopAt) {
				<-ticker.C
				seq++
				// Mutate trace ID bytes deterministically per batch so traces are distinct.
				for i, sp := range req.ResourceSpans[0].ScopeSpans[0].Spans {
					sp.TraceId[0] = byte(wid)
					sp.TraceId[1] = byte(seq)
					sp.TraceId[2] = byte(seq >> 8)
					sp.TraceId[3] = byte(i / 5) // 5 spans per trace
				}

				t0 := time.Now()
				resp, err := client.Export(context.Background(), req)
				dt := float64(time.Since(t0).Microseconds()) / 1000.0
				if err == nil {
					var rej uint64
					if resp.PartialSuccess != nil {
						rej = uint64(resp.PartialSuccess.RejectedSpans)
					}
					sentSpans.Add(uint64(*batchSpans) - rej)
					shedSpans.Add(rej)
					latMu.Lock()
					if len(latencies) < 20000 {
						latencies = append(latencies, dt)
					}
					latMu.Unlock()
				}
			}
		}(w)
	}
	wg.Wait()
	elapsed := time.Since(start).Seconds()

	if *captureProf != "" {
		resp, err := http.Get(*pprofAddr + "/debug/pprof/heap")
		if err == nil {
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			_ = os.WriteFile(filepath.Join(*captureProf, "heap.pprof"), b, 0o644)
		}
		profWG.Wait()
	}

	sort.Float64s(latencies)
	res := LoadResult{
		TargetSpansPerSec: *targetSPS,
		DurationSec:       elapsed,
		TotalSpansSent:    sentSpans.Load(),
		TotalSpansShed:    shedSpans.Load(),
		AchievedSPS:       float64(sentSpans.Load()) / elapsed,
		LatencyP50Ms:      pct(latencies, 0.50),
		LatencyP95Ms:      pct(latencies, 0.95),
		LatencyP99Ms:      pct(latencies, 0.99),
	}

	// Fetch server runtime & sampling stats.
	if resp, err := http.Get(*apiAddr + "/api/v1/stats/sampling"); err == nil {
		var body struct {
			Sampling struct {
				StorageSavingsPct float64 `json:"storage_savings_pct"`
			} `json:"sampling"`
			Runtime struct {
				HeapAllocMB  float64 `json:"heap_alloc_mb"`
				SysMB        float64 `json:"sys_mb"`
				NumGC        uint32  `json:"num_gc"`
				PauseTotalMs float64 `json:"pause_total_ms"`
			} `json:"runtime"`
		}
		if json.NewDecoder(resp.Body).Decode(&body) == nil {
			res.HeapAllocMB = body.Runtime.HeapAllocMB
			res.SysMB = body.Runtime.SysMB
			res.NumGC = body.Runtime.NumGC
			res.PauseTotalMs = body.Runtime.PauseTotalMs
			res.StorageSavingsPct = body.Sampling.StorageSavingsPct
		}
		resp.Body.Close()
	}

	outBytes, _ := json.MarshalIndent(res, "", "  ")
	fmt.Println(string(outBytes))
	if *outJSON != "" {
		_ = os.MkdirAll(filepath.Dir(*outJSON), 0o755)
		_ = os.WriteFile(*outJSON, outBytes, 0o644)
	}
}

func pct(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(float64(len(sorted)-1) * q)
	return sorted[idx]
}

func buildBatchRequest(wid, n int) *coltracepb.ExportTraceServiceRequest {
	spans := make([]*tracepb.Span, n)
	services := []string{"api-gateway", "checkout-service", "payment-service", "inventory-service", "inventory-db"}
	now := uint64(time.Now().UnixNano())
	for i := 0; i < n; i++ {
		spans[i] = &tracepb.Span{
			TraceId:           make([]byte, 16),
			SpanId:            []byte{byte(wid), 0, 0, 0, 0, 0, byte(i >> 8), byte(i + 1)},
			Name:              "Op/" + services[i%len(services)],
			StartTimeUnixNano: now,
			EndTimeUnixNano:   now + 12_000_000,
			Attributes: []*commonpb.KeyValue{
				{Key: "http.route", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "/api/v1/checkout"}}},
				{Key: "http.status_code", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 200}}},
			},
			Status: &tracepb.Status{Code: tracepb.Status_STATUS_CODE_OK},
		}
	}
	return &coltracepb.ExportTraceServiceRequest{
		ResourceSpans: []*tracepb.ResourceSpans{
			{
				Resource: &resourcepb.Resource{
					Attributes: []*commonpb.KeyValue{
						{Key: "service.name", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "loadgen-svc"}}},
					},
				},
				ScopeSpans: []*tracepb.ScopeSpans{{Spans: spans}},
			},
		},
	}
}
