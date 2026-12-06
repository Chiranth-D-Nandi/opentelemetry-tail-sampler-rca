# TracePulse Architecture

## 1. Provenance: Standards, Reference-Informed Designs, and Original Engineering

| Layer | Provenance | Details |
| :--- | :--- | :--- |
| **Wire Protocols & Semantic Conventions** | Standard | OTLP/gRPC (`:4317`), OTLP/HTTP (`:4318`, protobuf & JSON), W3C TraceContext IDs, OpenTelemetry `gen_ai.*` attributes |
| **ClickHouse Columnar Patterns & Critical-Path Concepts** | Reference-Informed | `MergeTree` ordering + `Delta`/`ZSTD(3)` codecs + `bloom_filter` `trace_id` index inspired by ClickStack/HyperDX; backward critical-path & exclusive self-time concepts informed by Google Dapper/Canopy literature |
| **Core Go Engine** | Independently Engineered | Pooled `model.Span` + `intern.Table`, priority-lane `RingBuffer`, 64-shard `TraceBuffer` with priority eviction, non-poisoning streaming log-histogram + EWMA + CUSUM baseline tracker, two-tier adaptive sampler, `IncidentAggregator`, and `gen_ai.*` bottleneck classifier |

---

## 2. Pooled Zero-Alloc OTLP Ingestion (`internal/ingest`, `internal/intern`, `internal/model`)

- **Fixed-Layout `model.Span`**: Uses `[16]byte` TraceID, `[8]byte` SpanID/ParentSpanID, 32-bit `intern.ID` for high-repetition strings (`service.name`, `span.name`, `http.route`, `gen_ai.request.model`), and an inline `[8]Attr` array instead of per-span `map[string]string`.
- **`sync.Pool` Recycling**: `model.AcquireSpan()` / `model.ReleaseSpan()` recycles spans end-to-end from OTLP decode through `TraceBuffer` drain.
- **Priority-Lane `RingBuffer`**: Reserves 12.5% of ring capacity for priority spans (`IsError()`, `FlagForceSample`, `FlagGenAIError`, `FlagToolRetryLoop`) under `PolicyShedHealthyFirst`, preventing healthy burst traffic from starving fault telemetry.

---

## 3. Sharded Lock-Striped `TraceBuffer` & Priority Eviction (`internal/sampler/buffer.go`)

- Active traces are partitioned across `64` shards using `xxhash.Sum64(traceID[:]) & 63`.
- Global memory usage is tracked via `atomic.Int64` using `sp.EstimatedBytes()`.
- When adding a span would exceed `--max-buffer-mb`, `evictPriorityLocked` evicts the oldest **healthy** trace in that shard first, protecting error, force-sampled, and GenAI-anomalous traces.
- Traces drain either when `--assembly-window` expires or `--root-grace` (`500ms`) elapses after the root span arrives.

---

## 4. Streaming Baselines & Two-Tier Adaptive Tail Sampling (`internal/stats`, `internal/sampler`)

- **64-Bucket Logarithmic Histogram**: Covers `0.01 ms` to `~21,000 ms` with `1.26x` bucket growth and periodic exponential decay (`*= 0.5` every 512 samples) for O(1), zero-allocation `p50`/`p95`/`p99` estimation.
- **EWMA & One-Sided CUSUM**: Detects sustained upward latency regime shifts (`z = (x - ewma) / std`, `cusumPos = max(0, cusumPos + z - 0.5)`, alarm at `4.5`).
- **Baseline Poisoning Prevention**: Tier-1 latency-tail and CUSUM-drift traces are **excluded** from updating the healthy latency baseline so a prolonged incident cannot inflate `p99` and mask itself.
- **Tier-1 (100% Retained)**: `RETAIN_FORCE_SAMPLE`, `RETAIN_ERROR`, `RETAIN_GENAI_ANOMALY`, `RETAIN_STRUCTURAL_ANOMALY` (repeated child ops >= 4 or span count > 3x baseline), `RETAIN_LATENCY_TAIL` (`dur > max(p99 * 1.5, 100ms)`), `RETAIN_CUSUM_DRIFT`.
- **Tier-2 (Budget-Aware Deterministic)**: Consistent `xxhash(traceID)` sampling dynamically throttled between `0.5%` and `5%` to stay within `TargetSpansPerSec`.

---

## 5. Streaming DAG Critical-Path & GenAI RCA (`internal/rca`, `internal/genai`)

1. **Clock-Skew Clamping**: `clampSkew` shifts/clamps child `[effStart, effEnd]` intervals to stay within parent bounds; orphan spans are promoted to independent roots.
2. **Exclusive Self-Time**: Computes `unionChildIntervals` over sorted child intervals and subtracts from `dur`, accurately isolating true work from parallel async fan-out wait time.
3. **Critical Path**: `markCriticalPath` walks backward from `primaryRoot.effEnd` along the latest-finishing blocking child chain.
4. **Incident Ranking**: `IncidentAggregator` scores candidates over a sliding window using `selfShare * (1 + zScore) + leafErrRate*2.5 + retryRate*1.8 + genAIRate*1.5`, ensuring innocent upstream callers (`api-gateway`, `checkout-service`) rank below the true leaf culprit.
5. **GenAI Analytics**: Parses `gen_ai.*` attributes to compute `DecodeNs = DurationNs - TTFTNs`, `ms/token`, micro-USD cost, tool-call retry loops, and `LLM_PREFILL_STALL` (`TTFT >= 60%` of LLM duration and `>= 400ms`).
