package ingest

import (
	"encoding/hex"
	"strconv"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

// NaiveSpan represents a typical unpooled Go collector span struct that allocates
// fresh strings, hex IDs, and attribute maps per span. Used as a controlled
// baseline in microbenchmarks to quantify TracePulse's pooling & interning gains.
type NaiveSpan struct {
	TraceID       string
	SpanID        string
	ParentSpanID  string
	ServiceName   string
	OperationName string
	StartTimeNs   int64
	EndTimeNs     int64
	DurationNs    int64
	StatusCode    uint8
	StatusMessage string
	Attributes    map[string]string
}

// DecodeResourceSpansNaive decodes OTLP spans without pooling, interning, or
// fixed-size arrays, allocating fresh heap objects on every span.
func DecodeResourceSpansNaive(rss []*tracepb.ResourceSpans) []*NaiveSpan {
	var out []*NaiveSpan
	for _, rs := range rss {
		svc := "unknown-service"
		if res := rs.GetResource(); res != nil {
			for _, kv := range res.GetAttributes() {
				if kv.GetKey() == "service.name" {
					svc = kv.GetValue().GetStringValue()
					break
				}
			}
		}
		for _, ss := range rs.GetScopeSpans() {
			for _, raw := range ss.GetSpans() {
				attrs := make(map[string]string, len(raw.GetAttributes()))
				for _, kv := range raw.GetAttributes() {
					v := kv.GetValue()
					if s := v.GetStringValue(); s != "" {
						attrs[kv.GetKey()] = s
					} else if iv := v.GetIntValue(); iv != 0 {
						attrs[kv.GetKey()] = strconv.FormatInt(iv, 10)
					}
				}
				var msg string
				var code uint8
				if st := raw.GetStatus(); st != nil {
					code = uint8(st.GetCode())
					msg = st.GetMessage()
				}
				out = append(out, &NaiveSpan{
					TraceID:       hex.EncodeToString(raw.GetTraceId()),
					SpanID:        hex.EncodeToString(raw.GetSpanId()),
					ParentSpanID:  hex.EncodeToString(raw.GetParentSpanId()),
					ServiceName:   svc,
					OperationName: raw.GetName(),
					StartTimeNs:   int64(raw.GetStartTimeUnixNano()),
					EndTimeNs:     int64(raw.GetEndTimeUnixNano()),
					DurationNs:    int64(raw.GetEndTimeUnixNano() - raw.GetStartTimeUnixNano()),
					StatusCode:    code,
					StatusMessage: msg,
					Attributes:    attrs,
				})
			}
		}
	}
	return out
}
