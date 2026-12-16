package rca

import (
	"math"
	"sort"
	"sync"
	"time"

	"github.com/tracepulse/tracepulse/internal/genai"
	"github.com/tracepulse/tracepulse/internal/intern"
	"github.com/tracepulse/tracepulse/internal/model"
	"github.com/tracepulse/tracepulse/internal/stats"
)

// AnomalyType classifies the dominant failure/degradation mode of an RCA incident.
type AnomalyType string

const (
	AnomalyLatencySpike     AnomalyType = "LATENCY_SPIKE"
	AnomalyErrorBurst       AnomalyType = "ERROR_BURST"
	AnomalyRetryStorm       AnomalyType = "RETRY_STORM"
	AnomalyCascadingTimeout AnomalyType = "CASCADING_TIMEOUT"
	AnomalyGenAIStall       AnomalyType = "GENAI_STALL"
)

// IncidentReport is a ranked root-cause attribution report emitted by the
// windowed incident aggregator.
type IncidentReport struct {
	ID                       string      `json:"id"`
	CulpritService           string      `json:"culprit_service"`
	CulpritOperation         string      `json:"culprit_operation"`
	AnomalyType              AnomalyType `json:"anomaly_type"`
	ConfidenceScore          float64     `json:"confidence_score"`
	SelfTimeDeltaMs          float64     `json:"self_time_delta_ms"`
	AvgCriticalSelfMs        float64     `json:"avg_critical_self_ms"`
	BaselineEWMAMs           float64     `json:"baseline_ewma_ms"`
	ErrorRate                float64     `json:"error_rate"`
	AnomalousTraceCount      int         `json:"anomalous_trace_count"`
	AffectedUpstreamServices []string    `json:"affected_upstream_services"`
	SampleTraceIDs           []string    `json:"sample_trace_ids"`
	FirstSeen                time.Time   `json:"first_seen"`
	LastSeen                 time.Time   `json:"last_seen"`
}

type observation struct {
	ts            time.Time
	traceID       string
	serviceID     intern.ID
	operationID   intern.ID
	selfTimeMs    float64
	totalTraceMs  float64
	isLeafError   bool
	isError       bool
	isRetry       bool
	isGenAIStall  bool
	isTimeout     bool
	upstreams     []intern.ID
}

// IncidentAggregator correlates anomalous trace critical paths over a sliding
// time window to rank true leaf root-cause culprits above upstream callers.
type IncidentAggregator struct {
	mu      sync.RWMutex
	window  time.Duration
	intern  *intern.Table
	tracker *stats.Tracker
	obs     []observation
}

// NewIncidentAggregator creates a windowed RCA incident aggregator.
func NewIncidentAggregator(window time.Duration, tbl *intern.Table, tracker *stats.Tracker) *IncidentAggregator {
	if window <= 0 {
		window = 60 * time.Second
	}
	return &IncidentAggregator{
		window:  window,
		intern:  tbl,
		tracker: tracker,
		obs:     make([]observation, 0, 1024),
	}
}

// Reset clears all buffered observations from the sliding RCA window.
func (a *IncidentAggregator) Reset() {
	a.mu.Lock()
	a.obs = a.obs[:0]
	a.mu.Unlock()
}

// RecordAnomalousTrace ingests an anomalous trace's DAG analysis and GenAI summary
// into the sliding RCA window.
func (a *IncidentAggregator) RecordAnomalousTrace(
	now time.Time,
	spans []*model.Span,
	dag *TraceDAGResult,
	genSum genai.TraceGenAISummary,
	decision model.SamplingDecision,
) {
	if dag == nil || len(dag.CriticalPath) == 0 {
		return
	}

	traceID := spans[0].TraceIDHex()
	totalMs := float64(dag.TotalDurationNs) / 1e6
	if totalMs <= 0 {
		totalMs = 1.0
	}

	// Collect distinct upstream services on the critical path.
	cpServices := make([]intern.ID, 0, len(dag.CriticalPath))
	seenSvc := make(map[intern.ID]bool, len(dag.CriticalPath))
	for _, sp := range dag.CriticalPath {
		if !seenSvc[sp.ServiceID] {
			seenSvc[sp.ServiceID] = true
			cpServices = append(cpServices, sp.ServiceID)
		}
	}

	var newObs []observation
	for _, sp := range dag.CriticalPath {
		sa := dag.SpanAnalyses[sp.SpanID]
		if sa == nil {
			continue
		}
		selfMs := float64(sa.ExclusiveSelfNs) / 1e6
		opCount := dag.RetryOps[[2]uint32{uint32(sp.ServiceID), uint32(sp.OperationID)}]
		isRetry := opCount >= 3 || (sp.Flags&model.FlagToolRetryLoop != 0)
		isGenAIStall := (sp.Flags&model.FlagHasGenAI != 0) && (genSum.PrefillBottleneck || genSum.Anomalous)
		isTimeout := sp.HTTPStatus == 504 || sp.HTTPStatus == 408 ||
			(sp.IsError() && !sa.IsLeafError && selfMs < totalMs*0.25)

		// Collect upstreams appearing before this service in the critical path.
		var upstreams []intern.ID
		for _, us := range cpServices {
			if us == sp.ServiceID {
				break
			}
			upstreams = append(upstreams, us)
		}

		newObs = append(newObs, observation{
			ts:           now,
			traceID:      traceID,
			serviceID:    sp.ServiceID,
			operationID:  sp.OperationID,
			selfTimeMs:   selfMs,
			totalTraceMs: totalMs,
			isLeafError:  sa.IsLeafError,
			isError:      sp.IsError(),
			isRetry:      isRetry,
			isGenAIStall: isGenAIStall,
			isTimeout:    isTimeout,
			upstreams:    upstreams,
		})
	}

	a.mu.Lock()
	a.obs = append(a.obs, newObs...)
	a.pruneLocked(now)
	a.mu.Unlock()
}

func (a *IncidentAggregator) pruneLocked(now time.Time) {
	cutoff := now.Add(-a.window)
	idx := 0
	for idx < len(a.obs) && a.obs[idx].ts.Before(cutoff) {
		idx++
	}
	if idx > 0 {
		copy(a.obs, a.obs[idx:])
		a.obs = a.obs[:len(a.obs)-idx]
	}
}

// ActiveIncidents computes and ranks current root-cause incidents over the sliding window.
func (a *IncidentAggregator) ActiveIncidents(now time.Time) []IncidentReport {
	a.mu.Lock()
	a.pruneLocked(now)
	snapshotObs := make([]observation, len(a.obs))
	copy(snapshotObs, a.obs)
	a.mu.Unlock()

	if len(snapshotObs) == 0 {
		return nil
	}

	type aggBucket struct {
		svcID       intern.ID
		opID        intern.ID
		count       int
		sumSelfMs   float64
		sumTotalMs  float64
		leafErrCnt  int
		errCnt      int
		retryCnt    int
		genAICnt    int
		timeoutCnt  int
		upstreams   map[intern.ID]bool
		traces      map[string]bool
		firstSeen   time.Time
		lastSeen    time.Time
	}

	buckets := make(map[stats.Key]*aggBucket)
	for _, o := range snapshotObs {
		k := stats.Key{ServiceID: o.serviceID, OperationID: o.operationID}
		b, ok := buckets[k]
		if !ok {
			b = &aggBucket{
				svcID:     o.serviceID,
				opID:      o.operationID,
				upstreams: make(map[intern.ID]bool),
				traces:    make(map[string]bool),
				firstSeen: o.ts,
				lastSeen:  o.ts,
			}
			buckets[k] = b
		}
		b.count++
		b.sumSelfMs += o.selfTimeMs
		b.sumTotalMs += o.totalTraceMs
		if o.isLeafError {
			b.leafErrCnt++
		}
		if o.isError {
			b.errCnt++
		}
		if o.isRetry {
			b.retryCnt++
		}
		if o.isGenAIStall {
			b.genAICnt++
		}
		if o.isTimeout {
			b.timeoutCnt++
		}
		for _, us := range o.upstreams {
			b.upstreams[us] = true
		}
		if len(b.traces) < 5 {
			b.traces[o.traceID] = true
		}
		if o.ts.Before(b.firstSeen) {
			b.firstSeen = o.ts
		}
		if o.ts.After(b.lastSeen) {
			b.lastSeen = o.ts
		}
	}

	reports := make([]IncidentReport, 0, len(buckets))
	for k, b := range buckets {
		avgSelfMs := b.sumSelfMs / float64(b.count)
		avgTotalMs := b.sumTotalMs / float64(b.count)
		selfShare := avgSelfMs / math.Max(avgTotalMs, 1.0)

		var baseEWMAMs, baseStdMs float64
		if snap, ok := a.tracker.Get(k.ServiceID, k.OperationID); ok {
			baseEWMAMs = snap.EWMAMs
			baseStdMs = snap.StdDevMs
		}
		selfDeltaMs := avgSelfMs - baseEWMAMs
		if selfDeltaMs < 0 {
			selfDeltaMs = 0
		}
		zScore := selfDeltaMs / math.Max(baseStdMs, 10.0)

		leafErrRate := float64(b.leafErrCnt) / float64(b.count)
		errRate := float64(b.errCnt) / float64(b.count)
		retryRate := float64(b.retryCnt) / float64(b.count)
		genAIRate := float64(b.genAICnt) / float64(b.count)

		// Score prioritizes exclusive self-time on critical path + leaf error origin + retries + GenAI stalls.
		// Innocent upstream callers have low selfShare and low leafErrRate, so they rank far below leaf culprits.
		rawScore := selfShare*(1.0+math.Min(zScore, 10.0)*0.35) +
			leafErrRate*2.5 +
			retryRate*1.8 +
			genAIRate*1.5 +
			math.Log1p(float64(len(b.traces)))*0.15

		// Filter out negligible contributors (e.g. healthy upstream gateways with <5% self-time and no leaf errors).
		if rawScore < 0.25 && leafErrRate == 0 && retryRate == 0 && genAIRate == 0 {
			continue
		}

		// Normalize confidence into [0.0, 0.99].
		conf := math.Min(0.99, rawScore/(rawScore+1.2))

		aType := AnomalyLatencySpike
		switch {
		case genAIRate >= 0.4:
			aType = AnomalyGenAIStall
		case retryRate >= 0.4:
			aType = AnomalyRetryStorm
		case leafErrRate >= 0.3:
			aType = AnomalyErrorBurst
		case float64(b.timeoutCnt)/float64(b.count) >= 0.4:
			aType = AnomalyCascadingTimeout
		}

		svcName := a.intern.Resolve(k.ServiceID)
		opName := a.intern.Resolve(k.OperationID)

		ups := make([]string, 0, len(b.upstreams))
		for uid := range b.upstreams {
			if name := a.intern.Resolve(uid); name != "" {
				ups = append(ups, name)
			}
		}
		sort.Strings(ups)

		sampleIDs := make([]string, 0, len(b.traces))
		for tid := range b.traces {
			sampleIDs = append(sampleIDs, tid)
		}
		sort.Strings(sampleIDs)

		reports = append(reports, IncidentReport{
			ID:                       svcName + ":" + opName,
			CulpritService:           svcName,
			CulpritOperation:         opName,
			AnomalyType:              aType,
			ConfidenceScore:          math.Round(conf*1000) / 1000,
			SelfTimeDeltaMs:          math.Round(selfDeltaMs*100) / 100,
			AvgCriticalSelfMs:        math.Round(avgSelfMs*100) / 100,
			BaselineEWMAMs:           math.Round(baseEWMAMs*100) / 100,
			ErrorRate:                math.Round(errRate*1000) / 1000,
			AnomalousTraceCount:      len(b.traces),
			AffectedUpstreamServices: ups,
			SampleTraceIDs:           sampleIDs,
			FirstSeen:                b.firstSeen,
			LastSeen:                 b.lastSeen,
		})
	}

	sort.Slice(reports, func(i, j int) bool {
		if reports[i].ConfidenceScore == reports[j].ConfidenceScore {
			return reports[i].SelfTimeDeltaMs > reports[j].SelfTimeDeltaMs
		}
		return reports[i].ConfidenceScore > reports[j].ConfidenceScore
	})
	return reports
}
