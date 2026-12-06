package storage

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/tracepulse/tracepulse/internal/model"
)

func TestMemoryStoreEvictionQueryAndTopology(t *testing.T) {
	store := NewMemoryStore(3)
	ctx := context.Background()

	// Insert 4 traces into a MemoryStore capped at 3 -> oldest ("t0") must be evicted.
	for i := 0; i < 4; i++ {
		tid := fmt.Sprintf("t%d", i)
		status := uint8(model.StatusOK)
		if i == 3 {
			status = uint8(model.StatusError)
		}
		recs := []model.SpanRecord{
			{
				TraceID:       tid,
				SpanID:        "s1",
				ServiceName:   "api-gateway",
				OperationName: "POST /checkout",
				StartTimeNs:   int64(1000 + i),
				DurationNs:    int64(50_000_000 * (i + 1)),
				StatusCode:    status,
			},
			{
				TraceID:       tid,
				SpanID:        "s2",
				ParentSpanID:  "s1",
				ServiceName:   "inventory-db",
				OperationName: "SELECT stock",
				StartTimeNs:   int64(1005 + i),
				DurationNs:    int64(30_000_000 * (i + 1)),
				StatusCode:    status,
			},
		}
		store.EnqueueSpans(recs)
		store.RecordTopologyEdges(ExtractTopologyEdges(recs))
	}

	if got, _ := store.GetTrace(ctx, "t0"); len(got) != 0 {
		t.Fatalf("expected t0 to be evicted, got %d spans", len(got))
	}
	if got, _ := store.GetTrace(ctx, "t3"); len(got) != 2 {
		t.Fatalf("expected t3 to have 2 spans, got %d", len(got))
	}

	errTraces, err := store.QueryTraces(ctx, TraceQuery{Status: "error"})
	if err != nil || len(errTraces) != 1 || errTraces[0].TraceID != "t3" {
		t.Fatalf("unexpected error query result: %+v (err=%v)", errTraces, err)
	}

	edges, err := store.GetTopology(ctx, time.Minute)
	if err != nil || len(edges) != 1 {
		t.Fatalf("expected 1 topology edge, got %+v (err=%v)", edges, err)
	}
	if edges[0].SourceService != "api-gateway" || edges[0].TargetService != "inventory-db" || edges[0].RequestCount != 4 {
		t.Fatalf("unexpected topology edge: %+v", edges[0])
	}

	comp, err := store.GetCompressionStats(ctx)
	if err != nil || comp.Backend != "memory" || comp.StoredSpans != 8 {
		t.Fatalf("unexpected compression stats: %+v (err=%v)", comp, err)
	}
}
