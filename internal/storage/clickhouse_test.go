package storage

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/tracepulse/tracepulse/internal/model"
)

// TestClickHouseIntegrationSmoke verifies connectivity, DDL creation, write/flush,
// point lookup, and compression stats against a live ClickHouse instance when
// CLICKHOUSE_TEST_ADDR is provided (e.g. 127.0.0.1:9000).
func TestClickHouseIntegrationSmoke(t *testing.T) {
	addr := os.Getenv("CLICKHOUSE_TEST_ADDR")
	if addr == "" {
		t.Skip("CLICKHOUSE_TEST_ADDR not set; skipping live ClickHouse integration smoke test")
	}
	db := os.Getenv("CLICKHOUSE_TEST_DB")
	if db == "" {
		db = "tracepulse_test"
	}
	user := os.Getenv("CLICKHOUSE_TEST_USER")
	if user == "" {
		user = "tracepulse"
	}
	pass := os.Getenv("CLICKHOUSE_TEST_PASSWORD")

	store, err := NewClickHouseStore(addr, db, user, pass, 100, time.Second)
	if err != nil {
		t.Fatalf("NewClickHouseStore: %v", err)
	}
	defer store.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := store.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	tid := "deadbeef000000000000000000000001"
	now := time.Now().UTC().UnixNano()
	store.EnqueueSpans([]model.SpanRecord{
		{
			TraceID:          tid,
			SpanID:           "0000000000000001",
			ServiceName:      "smoke-svc",
			OperationName:    "GET /smoke",
			StartTimeNs:      now,
			EndTimeNs:        now + 10_000_000,
			DurationNs:       10_000_000,
			StatusCode:       uint8(model.StatusOK),
			SamplingDecision: model.DecisionSampleBaseline,
		},
	})
	if err := store.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	got, err := store.GetTrace(ctx, tid)
	if err != nil {
		t.Fatalf("GetTrace: %v", err)
	}
	if len(got) != 1 || got[0].ServiceName != "smoke-svc" {
		t.Fatalf("unexpected GetTrace result: %+v", got)
	}

	if _, err := store.GetCompressionStats(ctx); err != nil {
		t.Fatalf("GetCompressionStats: %v", err)
	}
}
