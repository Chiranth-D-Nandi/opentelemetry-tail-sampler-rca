package sampler

import (
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/tracepulse/tracepulse/internal/genai"
	"github.com/tracepulse/tracepulse/internal/intern"
	"github.com/tracepulse/tracepulse/internal/model"
	"github.com/tracepulse/tracepulse/internal/rca"
	"github.com/tracepulse/tracepulse/internal/stats"
)

// Config tunes the two-tier adaptive tail sampler.
type Config struct {
	TailMultiplier        float64 // Retain if duration > p99 * TailMultiplier (default 1.5)
	MinLatencyThresholdMs float64 // Floor for tail latency trigger (default 100ms)
	TargetBaselineRate    float64 // Desired Tier-2 healthy sampling rate (default 0.05 = 5%)
	MinBaselineRate       float64 // Minimum Tier-2 rate under traffic surge (default 0.005 = 0.5%)
	TargetSpansPerSec     float64 // Target persisted spans/sec budget (default 2500)
	StructuralMultiplier  float64 // Retain if span count > baseline * StructuralMultiplier (default 3.0)
}

// DefaultConfig returns production-calibrated tail-sampling defaults.
func DefaultConfig() Config {
	return Config{
		TailMultiplier:        1.5,
		MinLatencyThresholdMs: 100.0,
		TargetBaselineRate:    0.05,
		MinBaselineRate:       0.005,
		TargetSpansPerSec:     2500,
		StructuralMultiplier:  3.0,
	}
}

// DecisionStats tracks live sampling counts for the Query API and UI.
type DecisionStats struct {
	TotalTracesEvaluated uint64            `json:"total_traces_evaluated"`
	TotalTracesRetained  uint64            `json:"total_traces_retained"`
	TotalTracesDropped   uint64            `json:"total_traces_dropped"`
	TotalSpansEvaluated  uint64            `json:"total_spans_evaluated"`
	TotalSpansRetained   uint64            `json:"total_spans_retained"`
	EffectiveSampleRate  float64           `json:"effective_baseline_rate"`
	StorageSavingsPct    float64           `json:"storage_savings_pct"`
	DecisionCounts       map[string]uint64 `json:"decision_counts"`
}

// Sampler implements TracePulse's Two-Tier Adaptive Tail-Sampling Engine.
type Sampler struct {
	cfg     Config
	intern  *intern.Table
	tracker *stats.Tracker
	rcaAgg  *rca.IncidentAggregator

	rateMu        sync.Mutex
	effectiveRate float64
	windowSpans   uint64
	windowStart   time.Time

	tracesEval    atomic.Uint64
	tracesRetain  atomic.Uint64
	tracesDrop    atomic.Uint64
	spansEval     atomic.Uint64
	spansRetain   atomic.Uint64

	decMu     sync.Mutex
	decisions map[model.SamplingDecision]uint64

	promDecisions *prometheus.CounterVec
	promRate      prometheus.Gauge
}

// NewSampler creates a Two-Tier Adaptive Tail Sampler.
func NewSampler(cfg Config, tbl *intern.Table, tracker *stats.Tracker, rcaAgg *rca.IncidentAggregator, reg prometheus.Registerer) *Sampler {
	if cfg.TailMultiplier <= 0 {
		cfg.TailMultiplier = 1.5
	}
	if cfg.TargetBaselineRate <= 0 {
		cfg.TargetBaselineRate = 0.05
	}
	if cfg.MinBaselineRate <= 0 {
		cfg.MinBaselineRate = 0.005
	}
	if cfg.StructuralMultiplier <= 0 {
		cfg.StructuralMultiplier = 3.0
	}
	if reg == nil {
		reg = prometheus.DefaultRegisterer
	}
	f := promauto.With(reg)
	return &Sampler{
		cfg:           cfg,
		intern:        tbl,
		tracker:       tracker,
		rcaAgg:        rcaAgg,
		effectiveRate: cfg.TargetBaselineRate,
		windowStart:   time.Now(),
		decisions:     make(map[model.SamplingDecision]uint64),
		promDecisions: f.NewCounterVec(prometheus.CounterOpts{
			Name: "tracepulse_tail_decisions_total",
			Help: "Total tail-sampling decisions by reason.",
		}, []string{"decision"}),
		promRate: f.NewGauge(prometheus.GaugeOpts{
			Name: "tracepulse_baseline_sample_rate",
			Help: "Current adaptive Tier-2 baseline sampling rate.",
		}),
	}
}

// EvaluateTrace scores an assembled trace, updates streaming baselines, runs
// critical-path DAG analysis on retained traces, and returns materialized
// SpanRecords (empty slice if dropped). Caller must still release spans!
func (s *Sampler) EvaluateTrace(entry *TraceEntry, now time.Time) (model.SamplingDecision, []model.SpanRecord, *rca.TraceDAGResult) {
	spans := entry.Spans
	n := len(spans)
	if n == 0 {
		return model.DecisionDropBaseline, nil, nil
	}

	s.tracesEval.Add(1)
	s.spansEval.Add(uint64(n))

	// Evaluate Tier-1 anomaly conditions against current streaming baselines BEFORE
	// updating baselines with this trace (so an extreme spike doesn't mask itself).
	decision, isTier1 := s.classifyTier1(spans, now)

	// Update streaming baselines ONLY on non-latency-anomalous traces so a sustained
	// incident does not poison the healthy P99/EWMA baseline and mask ongoing fault traces.
	if !isTier1 || (decision != model.DecisionRetainLatencyTail && decision != model.DecisionRetainCUSUMDrift) {
		var rootSpan *model.Span
		for _, sp := range spans {
			if sp.IsRoot() && rootSpan == nil {
				rootSpan = sp
			}
			s.tracker.RecordSpan(sp.ServiceID, sp.OperationID, sp.DurationNs, sp.IsError())
		}
		if rootSpan != nil {
			s.tracker.RecordTraceSpanCount(rootSpan.ServiceID, rootSpan.OperationID, n)
		}
	}

	if !isTier1 {
		// Tier 2: Budget-aware deterministic consistent-hash sampling.
		rate := s.currentRate(now, n)
		h := xxhash.Sum64(entry.TraceID[:]) % 10000
		if float64(h) < rate*10000.0 {
			decision = model.DecisionSampleBaseline
		} else {
			decision = model.DecisionDropBaseline
			s.recordDecision(decision, n, false)
			return decision, nil, nil
		}
	}

	s.recordDecision(decision, n, true)

	// Compute exact Critical-Path DAG & Exclusive Self-Time for all retained traces.
	dag := rca.AnalyzeTraceDAG(spans)
	if isTier1 && s.rcaAgg != nil {
		genSum := genai.AnalyzeTrace(spans, s.intern)
		s.rcaAgg.RecordAnomalousTrace(now, spans, dag, genSum, decision)
	}

	records := make([]model.SpanRecord, 0, n)
	for _, sp := range spans {
		var onCP bool
		var selfNs int64
		if sa := dag.SpanAnalyses[sp.SpanID]; sa != nil {
			onCP = sa.OnCriticalPath
			selfNs = sa.ExclusiveSelfNs
		}
		records = append(records, model.ResolveSpan(sp, s.intern, decision, onCP, selfNs))
	}

	return decision, records, dag
}

func (s *Sampler) classifyTier1(spans []*model.Span, _ time.Time) (model.SamplingDecision, bool) {
	opCounts := make(map[[2]uint32]int, len(spans))
	var rootSpan *model.Span

	for _, sp := range spans {
		if sp.Flags&model.FlagForceSample != 0 {
			return model.DecisionRetainForceSample, true
		}
		if sp.IsError() {
			return model.DecisionRetainError, true
		}
		if sp.IsRoot() && rootSpan == nil {
			rootSpan = sp
		}
		opCounts[[2]uint32{uint32(sp.ServiceID), uint32(sp.OperationID)}]++
	}

	// Check GenAI anomalies (TTFT prefill stall, tool retry loop, token budget, GenAI error).
	genSum := genai.AnalyzeTrace(spans, s.intern)
	if genSum.Anomalous {
		return model.DecisionRetainGenAIAnomaly, true
	}

	// Check structural anomaly: repeated identical child operations (retry storm)
	// or trace span count > 3x baseline.
	for _, cnt := range opCounts {
		if cnt >= 4 {
			return model.DecisionRetainStructural, true
		}
	}
	if rootSpan != nil {
		if snap, ok := s.tracker.Get(rootSpan.ServiceID, rootSpan.OperationID); ok && snap.Count >= 20 {
			if snap.AvgSpanCount >= 2.0 && float64(len(spans)) > snap.AvgSpanCount*s.cfg.StructuralMultiplier {
				return model.DecisionRetainStructural, true
			}
		}
	}

	// Check per-(service, operation) tail latency & CUSUM drift.
	for _, sp := range spans {
		durMs := float64(sp.DurationNs) / 1e6
		snap, ok := s.tracker.Get(sp.ServiceID, sp.OperationID)
		if !ok || snap.Count < 15 {
			// During cold-start warmup, retain traces exceeding the static floor.
			if durMs >= s.cfg.MinLatencyThresholdMs*2.5 {
				return model.DecisionRetainLatencyTail, true
			}
			continue
		}
		dynThreshold := math.Max(snap.P99Ms*s.cfg.TailMultiplier, s.cfg.MinLatencyThresholdMs)
		if durMs > dynThreshold {
			return model.DecisionRetainLatencyTail, true
		}
		if snap.CUSUMAlert && durMs > snap.EWMAMs*1.5 && durMs > 25.0 {
			return model.DecisionRetainCUSUMDrift, true
		}
	}

	return "", false
}

func (s *Sampler) currentRate(now time.Time, spanCount int) float64 {
	s.rateMu.Lock()
	defer s.rateMu.Unlock()

	s.windowSpans += uint64(spanCount)
	elapsed := now.Sub(s.windowStart).Seconds()
	if elapsed >= 2.0 {
		observedSPS := float64(s.windowSpans) / elapsed
		if s.cfg.TargetSpansPerSec > 0 && observedSPS > s.cfg.TargetSpansPerSec {
			ratio := s.cfg.TargetSpansPerSec / observedSPS
			s.effectiveRate = math.Max(s.cfg.MinBaselineRate, s.cfg.TargetBaselineRate*ratio)
		} else {
			// Smoothly recover toward TargetBaselineRate.
			s.effectiveRate = s.effectiveRate*0.7 + s.cfg.TargetBaselineRate*0.3
		}
		s.windowSpans = 0
		s.windowStart = now
		s.promRate.Set(s.effectiveRate)
	}
	return s.effectiveRate
}

func (s *Sampler) recordDecision(d model.SamplingDecision, spanCount int, retained bool) {
	if retained {
		s.tracesRetain.Add(1)
		s.spansRetain.Add(uint64(spanCount))
	} else {
		s.tracesDrop.Add(1)
	}
	s.decMu.Lock()
	s.decisions[d]++
	s.decMu.Unlock()
	s.promDecisions.WithLabelValues(string(d)).Inc()
}

// Reset clears all sampling counters, decision maps, token-bucket rate state,
// and underlying EWMA/CUSUM/histogram baselines.
func (s *Sampler) Reset() {
	if s.tracker != nil {
		s.tracker.Reset()
	}
	s.rateMu.Lock()
	s.effectiveRate = s.cfg.TargetBaselineRate
	s.windowSpans = 0
	s.windowStart = time.Now()
	s.rateMu.Unlock()
	s.promRate.Set(s.cfg.TargetBaselineRate)

	s.tracesEval.Store(0)
	s.tracesRetain.Store(0)
	s.tracesDrop.Store(0)
	s.spansEval.Store(0)
	s.spansRetain.Store(0)

	s.decMu.Lock()
	s.decisions = make(map[model.SamplingDecision]uint64)
	s.decMu.Unlock()
}

// Stats returns a snapshot of tail-sampling effectiveness and storage savings.
func (s *Sampler) Stats() DecisionStats {
	evalT := s.tracesEval.Load()
	retT := s.tracesRetain.Load()
	dropT := s.tracesDrop.Load()
	evalS := s.spansEval.Load()
	retS := s.spansRetain.Load()

	var savings float64
	if evalS > 0 {
		savings = (1.0 - float64(retS)/float64(evalS)) * 100.0
	}

	s.rateMu.Lock()
	rate := s.effectiveRate
	s.rateMu.Unlock()

	s.decMu.Lock()
	dc := make(map[string]uint64, len(s.decisions))
	for k, v := range s.decisions {
		dc[string(k)] = v
	}
	s.decMu.Unlock()

	return DecisionStats{
		TotalTracesEvaluated: evalT,
		TotalTracesRetained:  retT,
		TotalTracesDropped:   dropT,
		TotalSpansEvaluated:  evalS,
		TotalSpansRetained:   retS,
		EffectiveSampleRate:  rate,
		StorageSavingsPct:    math.Round(savings*100) / 100,
		DecisionCounts:       dc,
	}
}
