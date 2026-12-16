package storage

import (
	"context"
	"time"

	"github.com/tracepulse/tracepulse/internal/model"
	"github.com/tracepulse/tracepulse/internal/rca"
)

// TraceQuery filters traces in GET /api/v1/traces.
type TraceQuery struct {
	Service          string
	Operation        string
	Status           string // "error", "ok", ""
	SamplingDecision string
	GenAIModel       string
	MinDurationMs    float64
	MaxDurationMs    float64
	Since            time.Duration
	Limit            int
}

// TraceSummary is a lightweight trace row returned by GET /api/v1/traces.
type TraceSummary struct {
	TraceID          string                 `json:"trace_id"`
	RootService      string                 `json:"root_service"`
	RootOperation    string                 `json:"root_operation"`
	StartTimeNs      int64                  `json:"start_time_ns"`
	DurationMs       float64                `json:"duration_ms"`
	SpanCount        int                    `json:"span_count"`
	ErrorCount       int                    `json:"error_count"`
	SamplingDecision model.SamplingDecision `json:"sampling_decision"`
	GenAIModel       string                 `json:"gen_ai_model,omitempty"`
}

// TopologyEdge represents a directed service-to-service dependency edge.
type TopologyEdge struct {
	SourceService string  `json:"source_service"`
	TargetService string  `json:"target_service"`
	RequestCount  uint64  `json:"request_count"`
	ErrorCount    uint64  `json:"error_count"`
	ErrorRate     float64 `json:"error_rate"`
	P99Ms         float64 `json:"p99_ms"`
}

// CompressionStats reports ClickHouse on-disk compression metrics.
type CompressionStats struct {
	Backend           string  `json:"backend"`
	UncompressedBytes uint64  `json:"uncompressed_bytes"`
	CompressedBytes   uint64  `json:"compressed_bytes"`
	CompressionRatio  float64 `json:"compression_ratio"`
	StoredSpans       uint64  `json:"stored_spans"`
}

// Store is the persistence abstraction implemented by ClickHouseStore and MemoryStore.
type Store interface {
	EnqueueSpans(spans []model.SpanRecord)
	RecordTopologyEdges(edges []TopologyEdge)
	RecordIncidents(ctx context.Context, incidents []rca.IncidentReport) error
	QueryTraces(ctx context.Context, q TraceQuery) ([]TraceSummary, error)
	GetTrace(ctx context.Context, traceID string) ([]model.SpanRecord, error)
	GetTopology(ctx context.Context, since time.Duration) ([]TopologyEdge, error)
	GetCompressionStats(ctx context.Context) (CompressionStats, error)
	Ping(ctx context.Context) error
	Reset(ctx context.Context) error
	Flush(ctx context.Context) error
	Close() error
}

// ExtractTopologyEdges derives directed service->service edges from a trace's spans.
func ExtractTopologyEdges(spans []model.SpanRecord) []TopologyEdge {
	bySpan := make(map[string]SpanRecordRef, len(spans))
	for i := range spans {
		bySpan[spans[i].SpanID] = SpanRecordRef{
			svc:   spans[i].ServiceName,
			durMs: float64(spans[i].DurationNs) / 1e6,
			isErr: spans[i].StatusCode == uint8(model.StatusError) || spans[i].HTTPStatusCode >= 500,
		}
	}
	var edges []TopologyEdge
	for _, sp := range spans {
		if sp.ParentSpanID == "" {
			continue
		}
		parent, ok := bySpan[sp.ParentSpanID]
		if !ok || parent.svc == "" || sp.ServiceName == "" || parent.svc == sp.ServiceName {
			continue
		}
		isErr := uint64(0)
		if sp.StatusCode == uint8(model.StatusError) || sp.HTTPStatusCode >= 500 {
			isErr = 1
		}
		edges = append(edges, TopologyEdge{
			SourceService: parent.svc,
			TargetService: sp.ServiceName,
			RequestCount:  1,
			ErrorCount:    isErr,
			P99Ms:         float64(sp.DurationNs) / 1e6,
		})
	}
	return edges
}

type SpanRecordRef struct {
	svc   string
	durMs float64
	isErr bool
}
