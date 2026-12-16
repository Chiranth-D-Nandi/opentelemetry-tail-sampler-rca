package storage

import (
	"context"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tracepulse/tracepulse/internal/model"
	"github.com/tracepulse/tracepulse/internal/rca"
)

// MemoryStore is a thread-safe bounded in-memory Store implementation used for
// unit/integration tests and standalone local runs when ClickHouse is not running.
type MemoryStore struct {
	mu         sync.RWMutex
	maxTraces  int
	traceOrder []string
	traces     map[string][]model.SpanRecord
	topo       map[[2]string]*topoBucket
	stored     atomic.Uint64
}

// NewMemoryStore creates a bounded in-memory Store retaining up to maxTraces traces.
func NewMemoryStore(maxTraces int) *MemoryStore {
	if maxTraces <= 0 {
		maxTraces = 5000
	}
	return &MemoryStore{
		maxTraces: maxTraces,
		traces:    make(map[string][]model.SpanRecord, maxTraces),
		topo:      make(map[[2]string]*topoBucket),
	}
}

func (m *MemoryStore) EnqueueSpans(spans []model.SpanRecord) {
	if len(spans) == 0 {
		return
	}
	m.mu.Lock()
	for _, sp := range spans {
		if _, exists := m.traces[sp.TraceID]; !exists {
			if len(m.traceOrder) >= m.maxTraces {
				evictID := m.traceOrder[0]
				m.traceOrder = m.traceOrder[1:]
				delete(m.traces, evictID)
			}
			m.traceOrder = append(m.traceOrder, sp.TraceID)
		}
		m.traces[sp.TraceID] = append(m.traces[sp.TraceID], sp)
		m.stored.Add(1)
	}
	m.mu.Unlock()
}

func (m *MemoryStore) RecordTopologyEdges(edges []TopologyEdge) {
	if len(edges) == 0 {
		return
	}
	m.mu.Lock()
	for _, e := range edges {
		k := [2]string{e.SourceService, e.TargetService}
		b, ok := m.topo[k]
		if !ok {
			b = &topoBucket{}
			m.topo[k] = b
		}
		b.reqs += e.RequestCount
		b.errs += e.ErrorCount
		if e.P99Ms > b.maxMs {
			b.maxMs = e.P99Ms
		}
	}
	m.mu.Unlock()
}

func (m *MemoryStore) RecordIncidents(_ context.Context, _ []rca.IncidentReport) error {
	return nil
}

func (m *MemoryStore) QueryTraces(_ context.Context, q TraceQuery) ([]TraceSummary, error) {
	if q.Limit <= 0 || q.Limit > 200 {
		q.Limit = 50
	}
	m.mu.RLock()
	out := make([]TraceSummary, 0, q.Limit)
	// Iterate newest first.
	for i := len(m.traceOrder) - 1; i >= 0 && len(out) < q.Limit; i-- {
		tid := m.traceOrder[i]
		spans := m.traces[tid]
		if len(spans) == 0 {
			continue
		}
		var rootSvc, rootOp, aiModel string
		var startNs int64 = spans[0].StartTimeNs
		var maxDurNs int64
		var errCnt int
		var matchSvc = q.Service == ""
		var matchOp = q.Operation == ""
		var matchModel = q.GenAIModel == ""
		dec := spans[0].SamplingDecision

		for _, sp := range spans {
			if sp.ParentSpanID == "" {
				rootSvc = sp.ServiceName
				rootOp = sp.OperationName
			}
			if sp.StartTimeNs < startNs {
				startNs = sp.StartTimeNs
			}
			if sp.DurationNs > maxDurNs {
				maxDurNs = sp.DurationNs
			}
			if sp.StatusCode == uint8(model.StatusError) || sp.HTTPStatusCode >= 500 {
				errCnt++
			}
			if sp.GenAIModel != "" && aiModel == "" {
				aiModel = sp.GenAIModel
			}
			if sp.ServiceName == q.Service {
				matchSvc = true
			}
			if sp.OperationName == q.Operation {
				matchOp = true
			}
			if sp.GenAIModel == q.GenAIModel {
				matchModel = true
			}
		}
		if rootSvc == "" {
			rootSvc = spans[0].ServiceName
			rootOp = spans[0].OperationName
		}
		durMs := float64(maxDurNs) / 1e6
		if !matchSvc || !matchOp || !matchModel {
			continue
		}
		if q.Status == "error" && errCnt == 0 {
			continue
		}
		if q.SamplingDecision != "" && string(dec) != q.SamplingDecision {
			continue
		}
		if q.MinDurationMs > 0 && durMs < q.MinDurationMs {
			continue
		}
		out = append(out, TraceSummary{
			TraceID:          tid,
			RootService:      rootSvc,
			RootOperation:    rootOp,
			StartTimeNs:      startNs,
			DurationMs:       durMs,
			SpanCount:        len(spans),
			ErrorCount:       errCnt,
			SamplingDecision: dec,
			GenAIModel:       aiModel,
		})
	}
	m.mu.RUnlock()
	return out, nil
}

func (m *MemoryStore) GetTrace(_ context.Context, traceID string) ([]model.SpanRecord, error) {
	m.mu.RLock()
	src := m.traces[traceID]
	out := make([]model.SpanRecord, len(src))
	copy(out, src)
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		return out[i].StartTimeNs < out[j].StartTimeNs
	})
	return out, nil
}

func (m *MemoryStore) GetTopology(_ context.Context, _ time.Duration) ([]TopologyEdge, error) {
	m.mu.RLock()
	out := make([]TopologyEdge, 0, len(m.topo))
	for k, b := range m.topo {
		var errRate float64
		if b.reqs > 0 {
			errRate = float64(b.errs) / float64(b.reqs)
		}
		out = append(out, TopologyEdge{
			SourceService: k[0],
			TargetService: k[1],
			RequestCount:  b.reqs,
			ErrorCount:    b.errs,
			ErrorRate:     errRate,
			P99Ms:         b.maxMs,
		})
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		return out[i].RequestCount > out[j].RequestCount
	})
	return out, nil
}

func (m *MemoryStore) GetCompressionStats(_ context.Context) (CompressionStats, error) {
	n := m.stored.Load()
	return CompressionStats{
		Backend:           "memory",
		UncompressedBytes: n * 512,
		CompressedBytes:   n * 512,
		CompressionRatio:  1.0,
		StoredSpans:       n,
	}, nil
}

func (m *MemoryStore) Ping(_ context.Context) error { return nil }

func (m *MemoryStore) Reset(_ context.Context) error {
	m.mu.Lock()
	m.traceOrder = nil
	m.traces = make(map[string][]model.SpanRecord, m.maxTraces)
	m.topo = make(map[[2]string]*topoBucket)
	m.mu.Unlock()
	m.stored.Store(0)
	return nil
}

func (m *MemoryStore) Flush(_ context.Context) error { return nil }
func (m *MemoryStore) Close() error                  { return nil }
