package rca

import (
	"testing"
	"time"

	"github.com/tracepulse/tracepulse/internal/genai"
	"github.com/tracepulse/tracepulse/internal/intern"
	"github.com/tracepulse/tracepulse/internal/model"
	"github.com/tracepulse/tracepulse/internal/stats"
)

func makeSpan(tbl *intern.Table, tid [16]byte, sid, pid [8]byte, svc, op string, startMs, endMs int64, isErr bool) *model.Span {
	sp := model.AcquireSpan()
	sp.TraceID = tid
	sp.SpanID = sid
	sp.ParentSpanID = pid
	sp.ServiceID = tbl.Intern(svc)
	sp.OperationID = tbl.Intern(op)
	sp.StartTimeNs = startMs * 1_000_000
	sp.EndTimeNs = endMs * 1_000_000
	sp.DurationNs = (endMs - startMs) * 1_000_000
	if isErr {
		sp.Status = model.StatusError
	} else {
		sp.Status = model.StatusOK
	}
	return sp
}

func TestParallelFanOutCriticalPath(t *testing.T) {
	tbl := intern.NewTable()
	tid := [16]byte{1}
	sRoot := [8]byte{1}
	sFast := [8]byte{2}
	sSlow := [8]byte{3}
	sLeaf := [8]byte{4}

	// Root [0, 500ms] fans out in parallel to:
	// - fast-cache [10, 40ms] (NOT on critical path)
	// - inventory [10, 490ms] -> inventory-db [20, 480ms] (ON critical path)
	spans := []*model.Span{
		makeSpan(tbl, tid, sRoot, [8]byte{}, "api-gateway", "POST /checkout", 0, 500, false),
		makeSpan(tbl, tid, sFast, sRoot, "redis-cache", "GET cart", 10, 40, false),
		makeSpan(tbl, tid, sSlow, sRoot, "inventory", "Reserve", 10, 490, false),
		makeSpan(tbl, tid, sLeaf, sSlow, "inventory-db", "SELECT stock", 20, 480, false),
	}
	defer func() {
		for _, s := range spans {
			model.ReleaseSpan(s)
		}
	}()

	dag := AnalyzeTraceDAG(spans)
	if dag.SpanAnalyses[sFast].OnCriticalPath {
		t.Fatalf("fast parallel branch should NOT be on critical path")
	}
	if !dag.SpanAnalyses[sRoot].OnCriticalPath || !dag.SpanAnalyses[sSlow].OnCriticalPath || !dag.SpanAnalyses[sLeaf].OnCriticalPath {
		t.Fatalf("root -> inventory -> inventory-db must be on critical path")
	}
	// Root self-time = 500 - 480 = 20ms (since [10,40] is inside [10,490])
	if got := dag.SpanAnalyses[sRoot].ExclusiveSelfNs / 1e6; got != 20 {
		t.Fatalf("expected root exclusive self-time 20ms, got %dms", got)
	}
	// Leaf self-time = 460ms
	if got := dag.SpanAnalyses[sLeaf].ExclusiveSelfNs / 1e6; got != 460 {
		t.Fatalf("expected leaf exclusive self-time 460ms, got %dms", got)
	}
}

func TestClockSkewClampingAndOrphanSpans(t *testing.T) {
	tbl := intern.NewTable()
	tid := [16]byte{2}
	sRoot := [8]byte{1}
	sChild := [8]byte{2}
	sOrphan := [8]byte{3}

	// Child starts 50ms BEFORE parent (clock skew) and ends after parent.
	spans := []*model.Span{
		makeSpan(tbl, tid, sRoot, [8]byte{}, "gateway", "GET /", 100, 300, false),
		makeSpan(tbl, tid, sChild, sRoot, "auth", "Verify", 50, 350, false),
		makeSpan(tbl, tid, sOrphan, [8]byte{99}, "async-worker", "Log", 120, 150, false),
	}
	defer func() {
		for _, s := range spans {
			model.ReleaseSpan(s)
		}
	}()

	dag := AnalyzeTraceDAG(spans)
	if dag.RootSpan.SpanID != sRoot {
		t.Fatalf("expected primary root to be sRoot")
	}
	if sa := dag.SpanAnalyses[sChild]; sa.ExclusiveSelfNs < 0 {
		t.Fatalf("exclusive self time must never be negative under clock skew: %d", sa.ExclusiveSelfNs)
	}
	if _, ok := dag.SpanAnalyses[sOrphan]; !ok {
		t.Fatalf("orphan span missing from SpanAnalyses")
	}
}

func TestIncidentAggregatorRanksLeafCulpritFirst(t *testing.T) {
	tbl := intern.NewTable()
	tracker := stats.NewTracker()
	agg := NewIncidentAggregator(60*time.Second, tbl, tracker)

	// Warm up healthy baseline: api-gateway ~15ms self, checkout ~15ms self, inventory-db ~10ms self.
	gwSvc, gwOp := tbl.Intern("api-gateway"), tbl.Intern("POST /checkout")
	coSvc, coOp := tbl.Intern("checkout"), tbl.Intern("PlaceOrder")
	dbSvc, dbOp := tbl.Intern("inventory-db"), tbl.Intern("UPDATE stock")

	for i := 0; i < 40; i++ {
		tracker.RecordSpan(gwSvc, gwOp, 45*1e6, false)
		tracker.RecordSpan(coSvc, coOp, 30*1e6, false)
		tracker.RecordSpan(dbSvc, dbOp, 10*1e6, false)
	}

	now := time.Now()
	// Inject 10 traces with a +400ms latency spike in inventory-db cascading up.
	for i := 0; i < 10; i++ {
		tid := [16]byte{byte(i + 10)}
		s1, s2, s3 := [8]byte{1}, [8]byte{2}, [8]byte{3}
		spans := []*model.Span{
			makeSpan(tbl, tid, s1, [8]byte{}, "api-gateway", "POST /checkout", 0, 430, false),
			makeSpan(tbl, tid, s2, s1, "checkout", "PlaceOrder", 10, 420, false),
			makeSpan(tbl, tid, s3, s2, "inventory-db", "UPDATE stock", 20, 415, false),
		}
		dag := AnalyzeTraceDAG(spans)
		agg.RecordAnomalousTrace(now, spans, dag, genai.TraceGenAISummary{}, model.DecisionRetainLatencyTail)
		for _, s := range spans {
			model.ReleaseSpan(s)
		}
	}

	incidents := agg.ActiveIncidents(now)
	if len(incidents) == 0 {
		t.Fatalf("expected active incidents, got 0")
	}
	if incidents[0].CulpritService != "inventory-db" {
		t.Fatalf("expected top-1 RCA culprit to be inventory-db, got %s (op=%s)", incidents[0].CulpritService, incidents[0].CulpritOperation)
	}
}
