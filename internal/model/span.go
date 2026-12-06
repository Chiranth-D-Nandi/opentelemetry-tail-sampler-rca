package model

import (
	"encoding/hex"
	"sync"

	"github.com/tracepulse/tracepulse/internal/intern"
)

// MaxInlineAttrs is the fixed number of key/value attributes stored inline
// inside a pooled Span to avoid heap slice/map allocations on the hot path.
const MaxInlineAttrs = 8

// StatusCode mirrors OpenTelemetry Span Status_StatusCode.
type StatusCode uint8

const (
	StatusUnset StatusCode = 0
	StatusOK    StatusCode = 1
	StatusError StatusCode = 2
)

// SpanFlags encodes boolean properties in a single uint16 bitfield.
type SpanFlags uint16

const (
	FlagForceSample         SpanFlags = 1 << 0
	FlagHasGenAI            SpanFlags = 1 << 1
	FlagGenAIError          SpanFlags = 1 << 2
	FlagTokenBudgetExceeded SpanFlags = 1 << 3
	FlagToolRetryLoop       SpanFlags = 1 << 4
)

// Attr is a compact key-value attribute using interned IDs for keys and short string values.
type Attr struct {
	Key   intern.ID
	Value string
}

// GenAIMetrics holds parsed OpenTelemetry gen_ai.* semantic convention telemetry.
type GenAIMetrics struct {
	SystemID           intern.ID
	ModelID            intern.ID
	FinishReasonID     intern.ID
	InputTokens        int64
	OutputTokens       int64
	TTFTNs             int64 // Time to first token (prefill latency)
	DecodeNs           int64 // Total duration - TTFT
	ToolCallCount      uint16
	ToolRetryCount     uint16
	EstimatedCostMicro int64 // Micro-USD (1e-6 USD)
}

// Span is TracePulse's compact, pooled internal representation of an OTLP span.
// Fixed-size byte arrays and interned string IDs eliminate per-span map/slice allocations.
type Span struct {
	TraceID       [16]byte
	SpanID        [8]byte
	ParentSpanID  [8]byte
	ServiceID     intern.ID
	OperationID   intern.ID
	RouteID       intern.ID
	StartTimeNs   int64
	EndTimeNs     int64
	DurationNs    int64
	Status        StatusCode
	Kind          uint8
	HTTPStatus    uint16
	Flags         SpanFlags
	StatusMessage string

	GenAI GenAIMetrics

	AttrCount uint8
	Attrs     [MaxInlineAttrs]Attr
}

var spanPool = sync.Pool{
	New: func() any {
		return new(Span)
	},
}

// AcquireSpan returns a zeroed Span from the global sync.Pool.
func AcquireSpan() *Span {
	return spanPool.Get().(*Span)
}

// ReleaseSpan resets s and returns it to the global sync.Pool.
func ReleaseSpan(s *Span) {
	if s == nil {
		return
	}
	*s = Span{}
	spanPool.Put(s)
}

// Reset zeroes all fields of s in place.
func (s *Span) Reset() {
	*s = Span{}
}

// IsRoot returns true if ParentSpanID is all zeros.
func (s *Span) IsRoot() bool {
	var zero [8]byte
	return s.ParentSpanID == zero
}

// IsError returns true if the span has Error status or HTTP 5xx.
func (s *Span) IsError() bool {
	return s.Status == StatusError || s.HTTPStatus >= 500
}

// EstimatedBytes returns the approximate heap footprint of this Span in bytes
// for deterministic memory watermark accounting in the sharded TraceBuffer.
func (s *Span) EstimatedBytes() int64 {
	const baseSize = 256
	extra := len(s.StatusMessage)
	for i := uint8(0); i < s.AttrCount && i < MaxInlineAttrs; i++ {
		extra += len(s.Attrs[i].Value)
	}
	return int64(baseSize + extra)
}

// AddAttr appends an attribute if inline capacity remains.
func (s *Span) AddAttr(key intern.ID, val string) {
	if s.AttrCount < MaxInlineAttrs {
		s.Attrs[s.AttrCount] = Attr{Key: key, Value: val}
		s.AttrCount++
	}
}

// TraceIDHex returns the lowercase 32-char hex representation of TraceID.
func (s *Span) TraceIDHex() string {
	return hex.EncodeToString(s.TraceID[:])
}

// SpanIDHex returns the lowercase 16-char hex representation of SpanID.
func (s *Span) SpanIDHex() string {
	return hex.EncodeToString(s.SpanID[:])
}

// ParentSpanIDHex returns the lowercase 16-char hex representation of ParentSpanID,
// or "" if this is a root span.
func (s *Span) ParentSpanIDHex() string {
	if s.IsRoot() {
		return ""
	}
	return hex.EncodeToString(s.ParentSpanID[:])
}

// SamplingDecision records why a trace was retained or dropped by the tail sampler.
type SamplingDecision string

const (
	DecisionRetainError            SamplingDecision = "RETAIN_ERROR"
	DecisionRetainLatencyTail      SamplingDecision = "RETAIN_LATENCY_TAIL"
	DecisionRetainCUSUMDrift       SamplingDecision = "RETAIN_CUSUM_DRIFT"
	DecisionRetainStructural       SamplingDecision = "RETAIN_STRUCTURAL_ANOMALY"
	DecisionRetainGenAIAnomaly     SamplingDecision = "RETAIN_GENAI_ANOMALY"
	DecisionRetainForceSample      SamplingDecision = "RETAIN_FORCE_SAMPLE"
	DecisionSampleBaseline         SamplingDecision = "SAMPLE_BASELINE"
	DecisionDropBaseline           SamplingDecision = "DROP_BASELINE"
	DecisionEvictMemoryPressure    SamplingDecision = "EVICT_MEMORY_PRESSURE"
)

// SpanRecord is the materialized, resolved representation persisted to ClickHouse
// and served by the Query API.
type SpanRecord struct {
	TraceID            string            `json:"trace_id"`
	SpanID             string            `json:"span_id"`
	ParentSpanID       string            `json:"parent_span_id,omitempty"`
	ServiceName        string            `json:"service_name"`
	OperationName      string            `json:"operation_name"`
	HTTPRoute          string            `json:"http_route,omitempty"`
	StartTimeNs        int64             `json:"start_time_ns"`
	EndTimeNs          int64             `json:"end_time_ns"`
	DurationNs         int64             `json:"duration_ns"`
	StatusCode         uint8             `json:"status_code"`
	StatusMessage      string            `json:"status_message,omitempty"`
	SpanKind           uint8             `json:"span_kind"`
	HTTPStatusCode     uint16            `json:"http_status_code,omitempty"`
	SamplingDecision   SamplingDecision  `json:"sampling_decision"`
	OnCriticalPath     bool              `json:"on_critical_path"`
	ExclusiveSelfNs    int64             `json:"exclusive_self_ns"`
	GenAISystem        string            `json:"gen_ai_system,omitempty"`
	GenAIModel         string            `json:"gen_ai_model,omitempty"`
	GenAIInputTokens   int64             `json:"gen_ai_input_tokens,omitempty"`
	GenAIOutputTokens  int64             `json:"gen_ai_output_tokens,omitempty"`
	GenAITTFTNs        int64             `json:"gen_ai_ttft_ns,omitempty"`
	GenAIDecodeNs      int64             `json:"gen_ai_decode_ns,omitempty"`
	GenAIFinishReason  string            `json:"gen_ai_finish_reason,omitempty"`
	GenAICostMicroUSD  int64             `json:"gen_ai_cost_micro_usd,omitempty"`
	Attributes         map[string]string `json:"attributes,omitempty"`
}

// ResolveSpan converts a pooled Span into a resolved SpanRecord.
func ResolveSpan(s *Span, tbl *intern.Table, decision SamplingDecision, onCP bool, selfNs int64) SpanRecord {
	rec := SpanRecord{
		TraceID:           s.TraceIDHex(),
		SpanID:            s.SpanIDHex(),
		ParentSpanID:      s.ParentSpanIDHex(),
		ServiceName:       tbl.Resolve(s.ServiceID),
		OperationName:     tbl.Resolve(s.OperationID),
		HTTPRoute:         tbl.Resolve(s.RouteID),
		StartTimeNs:       s.StartTimeNs,
		EndTimeNs:         s.EndTimeNs,
		DurationNs:        s.DurationNs,
		StatusCode:        uint8(s.Status),
		StatusMessage:     s.StatusMessage,
		SpanKind:          s.Kind,
		HTTPStatusCode:    s.HTTPStatus,
		SamplingDecision:  decision,
		OnCriticalPath:    onCP,
		ExclusiveSelfNs:   selfNs,
		GenAISystem:       tbl.Resolve(s.GenAI.SystemID),
		GenAIModel:        tbl.Resolve(s.GenAI.ModelID),
		GenAIInputTokens:  s.GenAI.InputTokens,
		GenAIOutputTokens: s.GenAI.OutputTokens,
		GenAITTFTNs:       s.GenAI.TTFTNs,
		GenAIDecodeNs:     s.GenAI.DecodeNs,
		GenAIFinishReason: tbl.Resolve(s.GenAI.FinishReasonID),
		GenAICostMicroUSD: s.GenAI.EstimatedCostMicro,
	}
	if s.AttrCount > 0 {
		rec.Attributes = make(map[string]string, s.AttrCount)
		for i := uint8(0); i < s.AttrCount && i < MaxInlineAttrs; i++ {
			k := tbl.Resolve(s.Attrs[i].Key)
			if k != "" {
				rec.Attributes[k] = s.Attrs[i].Value
			}
		}
	}
	return rec
}
