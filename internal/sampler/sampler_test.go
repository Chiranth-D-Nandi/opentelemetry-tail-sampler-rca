package sampler

import (
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/tracepulse/tracepulse/internal/intern"
	"github.com/tracepulse/tracepulse/internal/model"
	"github.com/tracepulse/tracepulse/internal/rca"
	"github.com/tracepulse/tracepulse/internal/stats"
)

func TestTraceBufferPriorityEvictionPreservesErrors(t *testing.T) {
	// Cap buffer at ~1200 bytes (~4 spans).
	tb := NewTraceBuffer(1200, 10*time.Second, 2*time.Second)
	tbl := intern.NewTable()
	now := time.Now()

	// Insert an error trace into shard 0 (or same shard by using same TraceID prefix/bruteforce?
	// Instead, we fill enough traces so all shards hit pressure or target same TraceIDs).
	errTID := [16]byte{0xAA, 0xBB}
	errSpan := model.AcquireSpan()
	errSpan.TraceID = errTID
	errSpan.SpanID = [8]byte{1}
	errSpan.ServiceID = tbl.Intern("payment")
	errSpan.OperationID = tbl.Intern("Charge")
	errSpan.Status = model.StatusError
	tb.Add(errSpan, now)

	// Flood healthy traces across the same shard by finding TraceIDs that hash to shardIndex(errTID).
	targetShard := shardIndex(errTID)
	var healthyCount int
	for i := 1; i < 5000 && healthyCount < 20; i++ {
		tid := [16]byte{byte(i), byte(i >> 8), 0x01}
		if shardIndex(tid) != targetShard {
			continue
		}
		sp := model.AcquireSpan()
		sp.TraceID = tid
		sp.SpanID = [8]byte{byte(i)}
		sp.ServiceID = tbl.Intern("gateway")
		sp.OperationID = tbl.Intern("GET /health")
		sp.Status = model.StatusOK
		tb.Add(sp, now.Add(time.Duration(i)*time.Millisecond))
		healthyCount++
	}

	bytesUsed, _, evicted := tb.Stats()
	if bytesUsed > 1500 {
		t.Fatalf("buffer exceeded hard memory ceiling: %d bytes", bytesUsed)
	}
	if evicted == 0 {
		t.Fatalf("expected healthy traces to be evicted under memory pressure")
	}

	// Drain all and verify error trace survived!
	ready := tb.DrainReady(now.Add(20*time.Second), true)
	foundErr := false
	for _, e := range ready {
		if e.TraceID == errTID {
			foundErr = true
		}
		for _, sp := range e.Spans {
			model.ReleaseSpan(sp)
		}
	}
	if !foundErr {
		t.Fatalf("error trace was evicted instead of healthy traces!")
	}
}

func TestTwoTierAdaptiveSampling(t *testing.T) {
	tbl := intern.NewTable()
	tracker := stats.NewTracker()
	rcaAgg := rca.NewIncidentAggregator(60*time.Second, tbl, tracker)
	reg := prometheus.NewRegistry()
	smp := NewSampler(DefaultConfig(), tbl, tracker, rcaAgg, reg)

	svc := tbl.Intern("checkout")
	op := tbl.Intern("PlaceOrder")
	now := time.Now()

	// Warm up 50 healthy ~20ms spans.
	for i := 0; i < 50; i++ {
		tracker.RecordSpan(svc, op, 20*1e6, false)
	}

	// 1. Error trace -> 100% retained as RETAIN_ERROR.
	errSp := model.AcquireSpan()
	errSp.TraceID = [16]byte{1}
	errSp.SpanID = [8]byte{1}
	errSp.ServiceID = svc
	errSp.OperationID = op
	errSp.DurationNs = 20 * 1e6
	errSp.Status = model.StatusError
	dec, recs, _ := smp.EvaluateTrace(&TraceEntry{TraceID: errSp.TraceID, Spans: []*model.Span{errSp}}, now)
	model.ReleaseSpan(errSp)
	if dec != model.DecisionRetainError || len(recs) != 1 {
		t.Fatalf("expected RETAIN_ERROR, got %s", dec)
	}

	// 2. Tail latency trace (250ms >> p99*1.5) -> RETAIN_LATENCY_TAIL.
	tailSp := model.AcquireSpan()
	tailSp.TraceID = [16]byte{2}
	tailSp.SpanID = [8]byte{2}
	tailSp.ServiceID = svc
	tailSp.OperationID = op
	tailSp.DurationNs = 250 * 1e6
	tailSp.Status = model.StatusOK
	dec, recs, _ = smp.EvaluateTrace(&TraceEntry{TraceID: tailSp.TraceID, Spans: []*model.Span{tailSp}}, now)
	model.ReleaseSpan(tailSp)
	if dec != model.DecisionRetainLatencyTail || len(recs) != 1 {
		t.Fatalf("expected RETAIN_LATENCY_TAIL, got %s", dec)
	}

	// 3. Structural anomaly (retry storm: 5 identical child ops).
	var storm []*model.Span
	root := model.AcquireSpan()
	root.TraceID = [16]byte{3}
	root.SpanID = [8]byte{10}
	root.ServiceID = svc
	root.OperationID = op
	root.DurationNs = 50 * 1e6
	storm = append(storm, root)
	paySvc, payOp := tbl.Intern("payment"), tbl.Intern("Charge")
	for i := 0; i < 5; i++ {
		c := model.AcquireSpan()
		c.TraceID = [16]byte{3}
		c.SpanID = [8]byte{byte(20 + i)}
		c.ParentSpanID = root.SpanID
		c.ServiceID = paySvc
		c.OperationID = payOp
		c.DurationNs = 8 * 1e6
		storm = append(storm, c)
	}
	dec, _, _ = smp.EvaluateTrace(&TraceEntry{TraceID: [16]byte{3}, Spans: storm}, now)
	for _, s := range storm {
		model.ReleaseSpan(s)
	}
	if dec != model.DecisionRetainStructural {
		t.Fatalf("expected RETAIN_STRUCTURAL_ANOMALY, got %s", dec)
	}
}

func TestTraceBufferConcurrentRace(t *testing.T) {
	tb := NewTraceBuffer(16*1024*1024, 50*time.Millisecond, 10*time.Millisecond)
	tbl := intern.NewTable()
	var wg sync.WaitGroup

	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				sp := model.AcquireSpan()
				sp.TraceID = [16]byte{byte(gid), byte(i)}
				sp.SpanID = [8]byte{byte(i)}
				sp.ServiceID = tbl.Intern("svc")
				sp.OperationID = tbl.Intern("op")
				tb.Add(sp, time.Now())
			}
		}(g)
	}
	for g := 0; g < 2; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				entries := tb.DrainReady(time.Now().Add(100*time.Millisecond), false)
				for _, e := range entries {
					for _, sp := range e.Spans {
						model.ReleaseSpan(sp)
					}
				}
				time.Sleep(2 * time.Millisecond)
			}
		}()
	}
	wg.Wait()
	for _, e := range tb.DrainReady(time.Now(), true) {
		for _, sp := range e.Spans {
			model.ReleaseSpan(sp)
		}
	}
}
