package ingest

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/tracepulse/tracepulse/internal/intern"
	"github.com/tracepulse/tracepulse/internal/model"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

func buildSampleResourceSpans(numSpans int) []*tracepb.ResourceSpans {
	spans := make([]*tracepb.Span, numSpans)
	for i := 0; i < numSpans; i++ {
		spans[i] = &tracepb.Span{
			TraceId:           []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, byte(i)},
			SpanId:            []byte{1, 2, 3, 4, 5, 6, 7, byte(i)},
			Name:              "POST /api/v1/checkout",
			StartTimeUnixNano: 1700000000_000_000_000,
			EndTimeUnixNano:   1700000000_025_000_000,
			Attributes: []*commonpb.KeyValue{
				{Key: "http.route", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "/api/v1/checkout"}}},
				{Key: "http.status_code", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 200}}},
				{Key: "gen_ai.system", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "openai"}}},
				{Key: "gen_ai.request.model", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "gpt-4o"}}},
				{Key: "gen_ai.usage.input_tokens", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 256}}},
				{Key: "gen_ai.usage.output_tokens", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 64}}},
			},
			Status: &tracepb.Status{Code: tracepb.Status_STATUS_CODE_OK},
		}
	}
	return []*tracepb.ResourceSpans{
		{
			Resource: &resourcepb.Resource{
				Attributes: []*commonpb.KeyValue{
					{Key: "service.name", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "checkout-service"}}},
				},
			},
			ScopeSpans: []*tracepb.ScopeSpans{
				{Spans: spans},
			},
		},
	}
}

func TestRingBufferShedHealthyFirst(t *testing.T) {
	rb := NewRingBuffer(64, PolicyShedHealthyFirst, time.Millisecond)
	// Saturate normal lane (56 slots).
	for i := 0; i < 64; i++ {
		sp := model.AcquireSpan()
		sp.Status = model.StatusOK
		rb.Push(sp)
	}
	// An error span should still succeed via the priority lane!
	errSp := model.AcquireSpan()
	errSp.Status = model.StatusError
	if !rb.Push(errSp) {
		t.Fatalf("priority error span was shed despite priority lane")
	}
	ingested, shed := rb.Stats()
	if ingested == 0 || shed == 0 {
		t.Fatalf("expected both ingested (%d) and shed (%d) > 0", ingested, shed)
	}
}

func TestOTLPHTTPAndGRPCExport(t *testing.T) {
	tbl := intern.NewTable()
	rb := NewRingBuffer(1024, PolicyShedHealthyFirst, time.Millisecond)
	reg := prometheus.NewRegistry()
	recv := NewOTLPReceiver(tbl, rb, NewMetrics(reg))

	rss := buildSampleResourceSpans(5)
	req := &coltracepb.ExportTraceServiceRequest{ResourceSpans: rss}

	// Test gRPC handler directly.
	resp, err := recv.Export(context.Background(), req)
	if err != nil || resp.PartialSuccess != nil {
		t.Fatalf("gRPC Export failed: %v", err)
	}

	// Test HTTP /v1/traces handler.
	raw, _ := proto.Marshal(req)
	httpReq := httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader(raw))
	httpReq.Header.Set("Content-Type", "application/x-protobuf")
	w := httptest.NewRecorder()
	recv.ServeHTTP(w, httpReq)
	if w.Code != http.StatusOK {
		t.Fatalf("HTTP /v1/traces returned %d", w.Code)
	}

	ingested, _ := rb.Stats()
	if ingested != 10 {
		t.Fatalf("expected 10 ingested spans, got %d", ingested)
	}
}

func BenchmarkDecodePooled(b *testing.B) {
	tbl := intern.NewTable()
	rb := NewRingBuffer(1024, PolicyDropNewest, time.Millisecond)
	recv := NewOTLPReceiver(tbl, rb, nil)
	rss := buildSampleResourceSpans(100)
	dst := make([]*model.Span, 0, 100)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst = recv.DecodeResourceSpansPooled(rss, dst)
		for _, sp := range dst {
			model.ReleaseSpan(sp)
		}
	}
}

func BenchmarkDecodeNaive(b *testing.B) {
	rss := buildSampleResourceSpans(100)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := DecodeResourceSpansNaive(rss)
		if len(out) != 100 {
			b.Fatal("unexpected length")
		}
	}
}
