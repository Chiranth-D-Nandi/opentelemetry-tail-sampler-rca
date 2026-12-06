package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/tracepulse/tracepulse/internal/ingest"
	"github.com/tracepulse/tracepulse/internal/intern"
	"github.com/tracepulse/tracepulse/internal/model"
	"github.com/tracepulse/tracepulse/internal/rca"
	"github.com/tracepulse/tracepulse/internal/sampler"
	"github.com/tracepulse/tracepulse/internal/stats"
	"github.com/tracepulse/tracepulse/internal/storage"
)

func TestQueryAPIEndpointsAndWebUI(t *testing.T) {
	reg := prometheus.NewRegistry()
	tbl := intern.NewTable()
	ring := ingest.NewRingBuffer(1024, ingest.PolicyShedHealthyFirst, time.Millisecond)
	buf := sampler.NewTraceBuffer(16*1024*1024, time.Second, 200*time.Millisecond)
	tracker := stats.NewTracker()
	rcaAgg := rca.NewIncidentAggregator(60*time.Second, tbl, tracker)
	smp := sampler.NewSampler(sampler.DefaultConfig(), tbl, tracker, rcaAgg, reg)
	store := storage.NewMemoryStore(100)

	// Seed one error trace through Sampler -> MemoryStore.
	tid := [16]byte{0xDE, 0xAD, 0xBE, 0xEF}
	sRoot := model.AcquireSpan()
	sRoot.TraceID = tid
	sRoot.SpanID = [8]byte{1}
	sRoot.ServiceID = tbl.Intern("api-gateway")
	sRoot.OperationID = tbl.Intern("POST /checkout")
	sRoot.StartTimeNs = 1_000_000_000
	sRoot.EndTimeNs = 1_400_000_000
	sRoot.DurationNs = 400_000_000
	sRoot.Status = model.StatusError

	sLeaf := model.AcquireSpan()
	sLeaf.TraceID = tid
	sLeaf.SpanID = [8]byte{2}
	sLeaf.ParentSpanID = sRoot.SpanID
	sLeaf.ServiceID = tbl.Intern("inventory-db")
	sLeaf.OperationID = tbl.Intern("SELECT stock")
	sLeaf.StartTimeNs = 1_010_000_000
	sLeaf.EndTimeNs = 1_390_000_000
	sLeaf.DurationNs = 380_000_000
	sLeaf.Status = model.StatusError

	_, recs, _ := smp.EvaluateTrace(&sampler.TraceEntry{
		TraceID: tid,
		Spans:   []*model.Span{sRoot, sLeaf},
	}, time.Now())
	model.ReleaseSpan(sRoot)
	model.ReleaseSpan(sLeaf)

	store.EnqueueSpans(recs)
	store.RecordTopologyEdges(storage.ExtractTopologyEdges(recs))

	srv := NewServer(store, ring, buf, smp, rcaAgg, reg)

	for _, path := range []string{
		"/",
		"/healthz",
		"/readyz",
		"/metrics",
		"/api/v1/traces",
		"/api/v1/traces/" + recs[0].TraceID,
		"/api/v1/topology",
		"/api/v1/incidents",
		"/api/v1/stats/sampling",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s returned status %d: %s", path, w.Code, w.Body.String())
		}
		if path == "/api/v1/traces/"+recs[0].TraceID {
			var body struct {
				CriticalPathSpanIDs []string `json:"critical_path_span_ids"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body.CriticalPathSpanIDs) != 2 {
				t.Fatalf("expected 2 critical path spans, got %v (err=%v)", body.CriticalPathSpanIDs, err)
			}
		}
	}
}
