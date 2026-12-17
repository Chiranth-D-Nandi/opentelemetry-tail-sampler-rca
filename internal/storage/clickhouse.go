package storage

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/tracepulse/tracepulse/internal/model"
	"github.com/tracepulse/tracepulse/internal/rca"
)

const clickhouseDDL = `
CREATE TABLE IF NOT EXISTS tracepulse_spans (
    trace_id String CODEC(ZSTD(3)),
    span_id String CODEC(ZSTD(3)),
    parent_span_id String CODEC(ZSTD(3)),
    service_name LowCardinality(String),
    operation_name LowCardinality(String),
    http_route LowCardinality(String),
    start_time DateTime64(9) CODEC(Delta(8), ZSTD(3)),
    end_time DateTime64(9) CODEC(Delta(8), ZSTD(3)),
    duration_ns Int64 CODEC(Delta(8), ZSTD(3)),
    status_code UInt8 CODEC(ZSTD(3)),
    status_message String CODEC(ZSTD(3)),
    span_kind UInt8 CODEC(ZSTD(3)),
    http_status_code UInt16 CODEC(ZSTD(3)),
    sampling_decision LowCardinality(String),
    on_critical_path UInt8 CODEC(ZSTD(3)),
    exclusive_self_ns Int64 CODEC(Delta(8), ZSTD(3)),
    gen_ai_system LowCardinality(String),
    gen_ai_model LowCardinality(String),
    gen_ai_input_tokens Int64 CODEC(ZSTD(3)),
    gen_ai_output_tokens Int64 CODEC(ZSTD(3)),
    gen_ai_ttft_ns Int64 CODEC(ZSTD(3)),
    gen_ai_decode_ns Int64 CODEC(ZSTD(3)),
    gen_ai_finish_reason LowCardinality(String),
    gen_ai_cost_micro_usd Int64 CODEC(ZSTD(3)),
    attributes Map(String, String) CODEC(ZSTD(3)),
    INDEX idx_trace_id trace_id TYPE bloom_filter(0.01) GRANULARITY 1
) ENGINE = MergeTree()
ORDER BY (service_name, operation_name, toStartOfHour(start_time), start_time, trace_id)
TTL toDateTime(start_time) + INTERVAL 7 DAY
SETTINGS index_granularity = 8192;
`

const clickhouseREDTableDDL = `
CREATE TABLE IF NOT EXISTS tracepulse_red_1m (
    bucket DateTime,
    service_name LowCardinality(String),
    operation_name LowCardinality(String),
    requests SimpleAggregateFunction(sum, UInt64),
    errors SimpleAggregateFunction(sum, UInt64),
    duration_state AggregateFunction(quantiles(0.5, 0.95, 0.99), Float64)
) ENGINE = AggregatingMergeTree()
ORDER BY (service_name, operation_name, bucket)
TTL bucket + INTERVAL 30 DAY;
`

const clickhouseREDMVDDL = `
CREATE MATERIALIZED VIEW IF NOT EXISTS tracepulse_red_1m_mv
TO tracepulse_red_1m AS
SELECT
    toStartOfMinute(start_time) AS bucket,
    service_name,
    operation_name,
    count() AS requests,
    countIf(status_code = 2 OR http_status_code >= 500) AS errors,
    quantilesState(0.5, 0.95, 0.99)(toFloat64(duration_ns) / 1e6) AS duration_state
FROM tracepulse_spans
GROUP BY bucket, service_name, operation_name;
`

const clickhouseIncidentsDDL = `
CREATE TABLE IF NOT EXISTS tracepulse_incidents (
    incident_id String,
    culprit_service LowCardinality(String),
    culprit_operation LowCardinality(String),
    anomaly_type LowCardinality(String),
    confidence_score Float64,
    self_time_delta_ms Float64,
    error_rate Float64,
    anomalous_trace_count Int32,
    sample_trace_ids Array(String),
    recorded_at DateTime64(3)
) ENGINE = MergeTree()
ORDER BY (recorded_at, culprit_service, culprit_operation)
TTL toDateTime(recorded_at) + INTERVAL 14 DAY;
`

// ClickHouseStore is a batched native-protocol ClickHouse writer and query engine.
type ClickHouseStore struct {
	conn      driver.Conn
	batchSize int
	flushInt  time.Duration

	mu       sync.Mutex
	spanBuf  []model.SpanRecord
	topoMu   sync.Mutex
	topoAgg  map[[2]string]*topoBucket
	stopCh   chan struct{}
	doneCh   chan struct{}
	stored   atomic.Uint64
}

type topoBucket struct {
	reqs   uint64
	errs   uint64
	maxMs  float64
	p99Sum float64
}

// NewClickHouseStore connects to ClickHouse via native protocol, initializes the
// schema, and starts the asynchronous batch flusher.
func NewClickHouseStore(addr, database, user, password string, batchSize int, flushInterval time.Duration) (*ClickHouseStore, error) {
	if batchSize <= 0 {
		batchSize = 2000
	}
	if flushInterval <= 0 {
		flushInterval = time.Second
	}
	if database != "" && database != "default" {
		bootConn, err := clickhouse.Open(&clickhouse.Options{
			Addr: []string{addr},
			Auth: clickhouse.Auth{
				Database: "default",
				Username: user,
				Password: password,
			},
			DialTimeout: 5 * time.Second,
		})
		if err == nil {
			bctx, bcancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = bootConn.Exec(bctx, "CREATE DATABASE IF NOT EXISTS `"+database+"`")
			bcancel()
			_ = bootConn.Close()
		}
	}

	conn, err := clickhouse.Open(&clickhouse.Options{
		Addr: []string{addr},
		Auth: clickhouse.Auth{
			Database: database,
			Username: user,
			Password: password,
		},
		Settings: clickhouse.Settings{
			"max_execution_time": 60,
		},
		Compression: &clickhouse.Compression{
			Method: clickhouse.CompressionLZ4,
		},
		DialTimeout: 5 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("clickhouse open: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := conn.Ping(ctx); err != nil {
		return nil, fmt.Errorf("clickhouse ping: %w", err)
	}

	for _, ddl := range []string{clickhouseDDL, clickhouseREDTableDDL, clickhouseREDMVDDL, clickhouseIncidentsDDL} {
		if err := conn.Exec(ctx, ddl); err != nil {
			return nil, fmt.Errorf("clickhouse ddl: %w", err)
		}
	}

	s := &ClickHouseStore{
		conn:      conn,
		batchSize: batchSize,
		flushInt:  flushInterval,
		spanBuf:   make([]model.SpanRecord, 0, batchSize),
		topoAgg:   make(map[[2]string]*topoBucket),
		stopCh:    make(chan struct{}),
		doneCh:    make(chan struct{}),
	}
	go s.flushLoop()
	return s, nil
}

func (s *ClickHouseStore) flushLoop() {
	defer close(s.doneCh)
	ticker := time.NewTicker(s.flushInt)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = s.Flush(ctx)
			cancel()
		case <-s.stopCh:
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			_ = s.Flush(ctx)
			cancel()
			return
		}
	}
}

// EnqueueSpans buffers span records for asynchronous batch insertion.
func (s *ClickHouseStore) EnqueueSpans(spans []model.SpanRecord) {
	if len(spans) == 0 {
		return
	}
	s.mu.Lock()
	s.spanBuf = append(s.spanBuf, spans...)
	shouldFlush := len(s.spanBuf) >= s.batchSize
	s.mu.Unlock()

	if shouldFlush {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = s.Flush(ctx)
		cancel()
	}
}

// RecordTopologyEdges aggregates service-to-service edges in memory for fast /topology queries.
func (s *ClickHouseStore) RecordTopologyEdges(edges []TopologyEdge) {
	if len(edges) == 0 {
		return
	}
	s.topoMu.Lock()
	for _, e := range edges {
		k := [2]string{e.SourceService, e.TargetService}
		b, ok := s.topoAgg[k]
		if !ok {
			b = &topoBucket{}
			s.topoAgg[k] = b
		}
		b.reqs += e.RequestCount
		b.errs += e.ErrorCount
		if e.P99Ms > b.maxMs {
			b.maxMs = e.P99Ms
		}
		b.p99Sum += e.P99Ms
	}
	s.topoMu.Unlock()
}

// RecordIncidents persists active RCA incidents to ClickHouse.
func (s *ClickHouseStore) RecordIncidents(ctx context.Context, incidents []rca.IncidentReport) error {
	if len(incidents) == 0 {
		return nil
	}
	batch, err := s.conn.PrepareBatch(ctx, "INSERT INTO tracepulse_incidents")
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, inc := range incidents {
		if err := batch.Append(
			inc.ID,
			inc.CulpritService,
			inc.CulpritOperation,
			string(inc.AnomalyType),
			inc.ConfidenceScore,
			inc.SelfTimeDeltaMs,
			inc.ErrorRate,
			int32(inc.AnomalousTraceCount),
			inc.SampleTraceIDs,
			now,
		); err != nil {
			return err
		}
	}
	return batch.Send()
}

// Flush synchronously writes all buffered spans to ClickHouse.
func (s *ClickHouseStore) Flush(ctx context.Context) error {
	s.mu.Lock()
	if len(s.spanBuf) == 0 {
		s.mu.Unlock()
		return nil
	}
	toWrite := s.spanBuf
	s.spanBuf = make([]model.SpanRecord, 0, s.batchSize)
	s.mu.Unlock()

	batch, err := s.conn.PrepareBatch(ctx, "INSERT INTO tracepulse_spans")
	if err != nil {
		return err
	}
	for _, sp := range toWrite {
		var onCP uint8
		if sp.OnCriticalPath {
			onCP = 1
		}
		attrs := sp.Attributes
		if attrs == nil {
			attrs = map[string]string{}
		}
		if err := batch.Append(
			sp.TraceID,
			sp.SpanID,
			sp.ParentSpanID,
			sp.ServiceName,
			sp.OperationName,
			sp.HTTPRoute,
			time.Unix(0, sp.StartTimeNs).UTC(),
			time.Unix(0, sp.EndTimeNs).UTC(),
			sp.DurationNs,
			sp.StatusCode,
			sp.StatusMessage,
			sp.SpanKind,
			sp.HTTPStatusCode,
			string(sp.SamplingDecision),
			onCP,
			sp.ExclusiveSelfNs,
			sp.GenAISystem,
			sp.GenAIModel,
			sp.GenAIInputTokens,
			sp.GenAIOutputTokens,
			sp.GenAITTFTNs,
			sp.GenAIDecodeNs,
			sp.GenAIFinishReason,
			sp.GenAICostMicroUSD,
			attrs,
		); err != nil {
			return err
		}
	}
	if err := batch.Send(); err != nil {
		return err
	}
	s.stored.Add(uint64(len(toWrite)))
	return nil
}

// QueryTraces returns trace summaries matching q from ClickHouse.
func (s *ClickHouseStore) QueryTraces(ctx context.Context, q TraceQuery) ([]TraceSummary, error) {
	if q.Limit <= 0 || q.Limit > 200 {
		q.Limit = 50
	}
	if q.Since <= 0 {
		q.Since = 15 * time.Minute
	}
	cutoff := time.Now().UTC().Add(-q.Since)

	query := `
SELECT
    trace_id,
    anyIf(service_name, parent_span_id = '') AS root_svc,
    anyIf(operation_name, parent_span_id = '') AS root_op,
    min(toUnixTimestamp64Nano(start_time)) AS start_ns,
    toFloat64(max(duration_ns)) / 1e6 AS dur_ms,
    count() AS span_cnt,
    countIf(status_code = 2 OR http_status_code >= 500) AS err_cnt,
    any(sampling_decision) AS decision,
    anyIf(gen_ai_model, gen_ai_model != '') AS ai_model
FROM tracepulse_spans
WHERE start_time >= ?
`
	args := []any{cutoff}
	if q.Service != "" {
		query += " AND service_name = ?"
		args = append(args, q.Service)
	}
	if q.Operation != "" {
		query += " AND operation_name = ?"
		args = append(args, q.Operation)
	}
	if q.SamplingDecision != "" {
		query += " AND sampling_decision = ?"
		args = append(args, q.SamplingDecision)
	}
	if q.GenAIModel != "" {
		query += " AND gen_ai_model = ?"
		args = append(args, q.GenAIModel)
	}
	if q.Status == "error" {
		query += " AND (status_code = 2 OR http_status_code >= 500)"
	}
	query += " GROUP BY trace_id"
	if q.MinDurationMs > 0 {
		query += " HAVING dur_ms >= ?"
		args = append(args, q.MinDurationMs)
	}
	query += " ORDER BY start_ns DESC LIMIT ?"
	args = append(args, q.Limit)

	rows, err := s.conn.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TraceSummary
	for rows.Next() {
		var ts TraceSummary
		var dec string
		var cnt, errCnt uint64
		if err := rows.Scan(&ts.TraceID, &ts.RootService, &ts.RootOperation, &ts.StartTimeNs, &ts.DurationMs, &cnt, &errCnt, &dec, &ts.GenAIModel); err != nil {
			return nil, err
		}
		ts.SpanCount = int(cnt)
		ts.ErrorCount = int(errCnt)
		ts.SamplingDecision = model.SamplingDecision(dec)
		out = append(out, ts)
	}
	return out, rows.Err()
}

// GetTrace returns all spans for traceID ordered by start_time.
func (s *ClickHouseStore) GetTrace(ctx context.Context, traceID string) ([]model.SpanRecord, error) {
	rows, err := s.conn.Query(ctx, `
SELECT
    trace_id, span_id, parent_span_id, service_name, operation_name, http_route,
    toUnixTimestamp64Nano(start_time), toUnixTimestamp64Nano(end_time), duration_ns,
    status_code, status_message, span_kind, http_status_code, sampling_decision,
    on_critical_path, exclusive_self_ns,
    gen_ai_system, gen_ai_model, gen_ai_input_tokens, gen_ai_output_tokens,
    gen_ai_ttft_ns, gen_ai_decode_ns, gen_ai_finish_reason, gen_ai_cost_micro_usd,
    attributes
FROM tracepulse_spans
WHERE trace_id = ?
ORDER BY start_time ASC
`, traceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.SpanRecord
	for rows.Next() {
		var sp model.SpanRecord
		var dec string
		var onCP uint8
		if err := rows.Scan(
			&sp.TraceID, &sp.SpanID, &sp.ParentSpanID, &sp.ServiceName, &sp.OperationName, &sp.HTTPRoute,
			&sp.StartTimeNs, &sp.EndTimeNs, &sp.DurationNs,
			&sp.StatusCode, &sp.StatusMessage, &sp.SpanKind, &sp.HTTPStatusCode, &dec,
			&onCP, &sp.ExclusiveSelfNs,
			&sp.GenAISystem, &sp.GenAIModel, &sp.GenAIInputTokens, &sp.GenAIOutputTokens,
			&sp.GenAITTFTNs, &sp.GenAIDecodeNs, &sp.GenAIFinishReason, &sp.GenAICostMicroUSD,
			&sp.Attributes,
		); err != nil {
			return nil, err
		}
		sp.SamplingDecision = model.SamplingDecision(dec)
		sp.OnCriticalPath = onCP == 1
		out = append(out, sp)
	}
	return out, rows.Err()
}

// GetTopology returns live service dependency edges.
func (s *ClickHouseStore) GetTopology(_ context.Context, _ time.Duration) ([]TopologyEdge, error) {
	s.topoMu.Lock()
	out := make([]TopologyEdge, 0, len(s.topoAgg))
	for k, b := range s.topoAgg {
		var errRate float64
		if b.reqs > 0 {
			errRate = float64(b.errs) / float64(b.reqs)
		}
		out = append(out, TopologyEdge{
			SourceService: k[0],
			TargetService: k[1],
			RequestCount:  b.reqs,
			ErrorCount:    b.errs,
			ErrorRate:     errRate,
			P99Ms:         b.maxMs,
		})
	}
	s.topoMu.Unlock()

	sort.Slice(out, func(i, j int) bool {
		return out[i].RequestCount > out[j].RequestCount
	})
	return out, nil
}

// GetCompressionStats queries ClickHouse system.parts for exact on-disk compression ratio.
func (s *ClickHouseStore) GetCompressionStats(ctx context.Context) (CompressionStats, error) {
	cs := CompressionStats{
		Backend:     "clickhouse",
		StoredSpans: s.stored.Load(),
	}
	row := s.conn.QueryRow(ctx, `
SELECT
    coalesce(sum(data_uncompressed_bytes), 0),
    coalesce(sum(data_compressed_bytes), 0),
    coalesce(sum(rows), 0)
FROM system.parts
WHERE active AND table = 'tracepulse_spans'
`)
	var rows uint64
	if err := row.Scan(&cs.UncompressedBytes, &cs.CompressedBytes, &rows); err != nil {
		return cs, err
	}
	if rows > 0 {
		cs.StoredSpans = rows
	}
	if cs.CompressedBytes > 0 {
		cs.CompressionRatio = float64(cs.UncompressedBytes) / float64(cs.CompressedBytes)
	}
	return cs, nil
}

// Ping verifies ClickHouse connectivity via SELECT 1.
func (s *ClickHouseStore) Ping(ctx context.Context) error {
	var one uint8
	return s.conn.QueryRow(ctx, "SELECT 1").Scan(&one)
}

// Reset truncates demo tables and clears in-memory topology/buffer state.
func (s *ClickHouseStore) Reset(ctx context.Context) error {
	s.mu.Lock()
	s.spanBuf = s.spanBuf[:0]
	s.mu.Unlock()

	s.topoMu.Lock()
	s.topoAgg = make(map[[2]string]*topoBucket)
	s.topoMu.Unlock()

	for _, tbl := range []string{"tracepulse_spans", "tracepulse_red_1m", "tracepulse_incidents"} {
		if err := s.conn.Exec(ctx, "TRUNCATE TABLE IF EXISTS "+tbl); err != nil {
			return err
		}
	}
	s.stored.Store(0)
	return nil
}

// Close flushes all pending spans and closes the ClickHouse connection.
func (s *ClickHouseStore) Close() error {
	close(s.stopCh)
	<-s.doneCh
	return s.conn.Close()
}
