package ingest

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tracepulse/tracepulse/internal/genai"
	"github.com/tracepulse/tracepulse/internal/intern"
	"github.com/tracepulse/tracepulse/internal/model"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// OTLPReceiver handles OTLP gRPC and HTTP trace ingestion with pooled Span allocation.
type OTLPReceiver struct {
	coltracepb.UnimplementedTraceServiceServer
	intern  *intern.Table
	ring    *RingBuffer
	metrics *Metrics
	bufPool sync.Pool
}

// NewOTLPReceiver constructs a pooled OTLP receiver.
func NewOTLPReceiver(tbl *intern.Table, ring *RingBuffer, metrics *Metrics) *OTLPReceiver {
	return &OTLPReceiver{
		intern:  tbl,
		ring:    ring,
		metrics: metrics,
		bufPool: sync.Pool{
			New: func() any {
				b := make([]byte, 0, 32*1024)
				return &b
			},
		},
	}
}

// Export implements OTLP/gRPC TraceServiceServer.Export.
func (r *OTLPReceiver) Export(ctx context.Context, req *coltracepb.ExportTraceServiceRequest) (*coltracepb.ExportTraceServiceResponse, error) {
	start := time.Now()
	accepted, rejected := r.processResourceSpans(req.GetResourceSpans())
	if r.metrics != nil {
		if accepted > 0 {
			r.metrics.SpansIngested.Add(float64(accepted))
		}
		if rejected > 0 {
			r.metrics.SpansShed.Add(float64(rejected))
		}
		r.metrics.QueueFillRatio.Set(r.ring.FillRatio())
		r.metrics.IngestLatency.Observe(time.Since(start).Seconds())
	}
	resp := &coltracepb.ExportTraceServiceResponse{}
	if rejected > 0 {
		resp.PartialSuccess = &coltracepb.ExportTracePartialSuccess{
			RejectedSpans: int64(rejected),
			ErrorMessage:  "tracepulse ingestion ring buffer backpressure",
		}
	}
	return resp, nil
}

// ServeHTTP handles OTLP/HTTP POST /v1/traces (protobuf or JSON).
func (r *OTLPReceiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	start := time.Now()

	bp := r.bufPool.Get().(*[]byte)
	buf := (*bp)[:0]
	defer func() {
		if cap(buf) <= 4*1024*1024 {
			*bp = buf[:0]
			r.bufPool.Put(bp)
		}
	}()

	limited := io.LimitReader(req.Body, 8*1024*1024)
	var err error
	buf, err = readAllInto(limited, buf)
	if err != nil {
		http.Error(w, "failed to read body", http.StatusBadRequest)
		return
	}

	var otlpReq coltracepb.ExportTraceServiceRequest
	ct := req.Header.Get("Content-Type")
	if strings.Contains(ct, "application/json") {
		err = protojson.Unmarshal(buf, &otlpReq)
	} else {
		err = proto.Unmarshal(buf, &otlpReq)
	}
	if err != nil {
		http.Error(w, "invalid OTLP payload", http.StatusBadRequest)
		return
	}

	accepted, rejected := r.processResourceSpans(otlpReq.GetResourceSpans())
	if r.metrics != nil {
		if accepted > 0 {
			r.metrics.SpansIngested.Add(float64(accepted))
		}
		if rejected > 0 {
			r.metrics.SpansShed.Add(float64(rejected))
		}
		r.metrics.QueueFillRatio.Set(r.ring.FillRatio())
		r.metrics.IngestLatency.Observe(time.Since(start).Seconds())
	}

	resp := &coltracepb.ExportTraceServiceResponse{}
	if rejected > 0 {
		resp.PartialSuccess = &coltracepb.ExportTracePartialSuccess{
			RejectedSpans: int64(rejected),
			ErrorMessage:  "tracepulse ingestion ring buffer backpressure",
		}
	}

	var out []byte
	if strings.Contains(ct, "application/json") {
		out, _ = protojson.Marshal(resp)
		w.Header().Set("Content-Type", "application/json")
	} else {
		out, _ = proto.Marshal(resp)
		w.Header().Set("Content-Type", "application/x-protobuf")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

func readAllInto(r io.Reader, dst []byte) ([]byte, error) {
	for {
		if len(dst) == cap(dst) {
			newCap := cap(dst) * 2
			if newCap == 0 {
				newCap = 4096
			}
			grown := make([]byte, len(dst), newCap)
			copy(grown, dst)
			dst = grown
		}
		n, err := r.Read(dst[len(dst):cap(dst)])
		dst = dst[:len(dst)+n]
		if err != nil {
			if err == io.EOF {
				return dst, nil
			}
			return dst, err
		}
	}
}

// processResourceSpans decodes OTLP spans into pooled model.Span structs and pushes them
// into the bounded ring buffer. Exported for direct microbenchmarking via ProcessResourceSpans.
func (r *OTLPReceiver) processResourceSpans(rss []*tracepb.ResourceSpans) (accepted, rejected int) {
	for _, rs := range rss {
		var svcID intern.ID
		if res := rs.GetResource(); res != nil {
			for _, kv := range res.GetAttributes() {
				if kv.GetKey() == "service.name" {
					svcID = r.intern.Intern(kv.GetValue().GetStringValue())
					break
				}
			}
		}
		if svcID == intern.EmptyID {
			svcID = r.intern.Intern("unknown-service")
		}

		for _, ss := range rs.GetScopeSpans() {
			for _, raw := range ss.GetSpans() {
				sp := model.AcquireSpan()
				r.decodeSpanInto(raw, svcID, sp)
				if r.ring.Push(sp) {
					accepted++
				} else {
					model.ReleaseSpan(sp)
					rejected++
				}
			}
		}
	}
	return accepted, rejected
}

// DecodeResourceSpansPooled decodes OTLP ResourceSpans into a pre-allocated slice of pooled Spans.
// Used by benchmarks and tests to isolate decode allocation cost.
func (r *OTLPReceiver) DecodeResourceSpansPooled(rss []*tracepb.ResourceSpans, dst []*model.Span) []*model.Span {
	dst = dst[:0]
	for _, rs := range rss {
		var svcID intern.ID
		if res := rs.GetResource(); res != nil {
			for _, kv := range res.GetAttributes() {
				if kv.GetKey() == "service.name" {
					svcID = r.intern.Intern(kv.GetValue().GetStringValue())
					break
				}
			}
		}
		for _, ss := range rs.GetScopeSpans() {
			for _, raw := range ss.GetSpans() {
				sp := model.AcquireSpan()
				r.decodeSpanInto(raw, svcID, sp)
				dst = append(dst, sp)
			}
		}
	}
	return dst
}

func (r *OTLPReceiver) decodeSpanInto(raw *tracepb.Span, svcID intern.ID, sp *model.Span) {
	copy(sp.TraceID[:], raw.GetTraceId())
	copy(sp.SpanID[:], raw.GetSpanId())
	copy(sp.ParentSpanID[:], raw.GetParentSpanId())

	sp.ServiceID = svcID
	sp.OperationID = r.intern.Intern(raw.GetName())
	sp.StartTimeNs = int64(raw.GetStartTimeUnixNano())
	sp.EndTimeNs = int64(raw.GetEndTimeUnixNano())
	if sp.EndTimeNs >= sp.StartTimeNs {
		sp.DurationNs = sp.EndTimeNs - sp.StartTimeNs
	}
	sp.Kind = uint8(raw.GetKind())

	if st := raw.GetStatus(); st != nil {
		sp.Status = model.StatusCode(st.GetCode())
		if sp.Status == model.StatusError {
			sp.StatusMessage = st.GetMessage()
		}
	}

	for _, kv := range raw.GetAttributes() {
		k := kv.GetKey()
		v := kv.GetValue()
		switch k {
		case "http.route":
			sp.RouteID = r.intern.Intern(v.GetStringValue())
		case "http.status_code", "http.response.status_code":
			if iv := v.GetIntValue(); iv > 0 && iv < 65536 {
				sp.HTTPStatus = uint16(iv)
			}
		case "tracepulse.force_sample":
			if v.GetBoolValue() {
				sp.Flags |= model.FlagForceSample
			}
		case "gen_ai.system":
			sp.Flags |= model.FlagHasGenAI
			sp.GenAI.SystemID = r.intern.Intern(v.GetStringValue())
		case "gen_ai.request.model":
			sp.Flags |= model.FlagHasGenAI
			sp.GenAI.ModelID = r.intern.Intern(v.GetStringValue())
		case "gen_ai.usage.input_tokens":
			sp.Flags |= model.FlagHasGenAI
			sp.GenAI.InputTokens = v.GetIntValue()
		case "gen_ai.usage.output_tokens":
			sp.Flags |= model.FlagHasGenAI
			sp.GenAI.OutputTokens = v.GetIntValue()
		case "gen_ai.server.time_to_first_token":
			sp.Flags |= model.FlagHasGenAI
			// Support either nanoseconds (int) or seconds (double) per OTel GenAI semconv.
			if iv := v.GetIntValue(); iv > 0 {
				sp.GenAI.TTFTNs = iv
			} else if dv := v.GetDoubleValue(); dv > 0 {
				sp.GenAI.TTFTNs = int64(dv * 1e9)
			}
		case "gen_ai.response.finish_reasons":
			sp.Flags |= model.FlagHasGenAI
			if arr := v.GetArrayValue(); arr != nil && len(arr.Values) > 0 {
				sp.GenAI.FinishReasonID = r.intern.Intern(arr.Values[0].GetStringValue())
			} else if sv := v.GetStringValue(); sv != "" {
				sp.GenAI.FinishReasonID = r.intern.Intern(sv)
			}
		case "gen_ai.tool.call.count":
			sp.Flags |= model.FlagHasGenAI
			sp.GenAI.ToolCallCount = uint16(v.GetIntValue())
		case "gen_ai.tool.retry.count":
			sp.Flags |= model.FlagHasGenAI
			sp.GenAI.ToolRetryCount = uint16(v.GetIntValue())
		default:
			if sp.AttrCount < model.MaxInlineAttrs {
				sp.AddAttr(r.intern.Intern(k), anyValueToString(v))
			}
		}
	}

	genai.FinalizeSpan(sp, r.intern)
}

func anyValueToString(v *commonpb.AnyValue) string {
	if v == nil {
		return ""
	}
	switch val := v.Value.(type) {
	case *commonpb.AnyValue_StringValue:
		return val.StringValue
	case *commonpb.AnyValue_IntValue:
		return strconv.FormatInt(val.IntValue, 10)
	case *commonpb.AnyValue_DoubleValue:
		return strconv.FormatFloat(val.DoubleValue, 'f', -1, 64)
	case *commonpb.AnyValue_BoolValue:
		if val.BoolValue {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}
