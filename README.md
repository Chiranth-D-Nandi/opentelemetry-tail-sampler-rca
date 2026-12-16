# TracePulse

**High-Throughput, Memory-Bounded Adaptive Tail-Sampling & Critical-Path Root-Cause Attribution (RCA) Engine in Go**

TracePulse is a native Go 1.24+ distributed tracing engine supporting OTLP/gRPC (`:4317`) and OTLP/HTTP (`:4318`), ClickHouse columnar storage, Kubernetes deployment (`deploy/k8s/`), Prometheus metrics (`/metrics`), and first-class OpenTelemetry GenAI / LLM span analytics (`gen_ai.*`).

---

## Live Demo

- **Interactive Demo Runbook**: See [DEMO.md](DEMO.md) for the **$0.00/mo** Vercel (`frontend/`) + Render Free Docker (`Dockerfile.demo` with Go + ClickHouse OSS) deployment. *(Simulated 8-service + `ai-advisor` mesh driving real OTLP into the real engine on a single free-tier node; repo benchmarks below are from dedicated load tests.)*

## Live Web Explorer

![TracePulse Web Explorer](docs/web_explorer.png)

---

## Why TracePulse Beats Thin `opentelemetry-collector` Wrappers

| Problem | Stock OTel Collector / Naive Pipelines | TracePulse Native Go Solution |
| :--- | :--- | :--- |
| **Memory Explosion / OOM Under Retry Storms** | Unbounded `tail_sampling` memory growth & high GC pause amplification | Pooled `model.Span` (`sync.Pool`, **0 allocs/op** decode), interned string IDs, bounded `RingBuffer` (`SHED_HEALTHY_FIRST`), 64-shard `TraceBuffer` with hard `--max-buffer-mb` watermark & priority eviction (healthy traces evicted first) |
| **Static Tail-Sampling Rules** | Manual per-route millisecond thresholds that rot as services evolve | Streaming per-`(service, operation)` 64-bucket log-histogram (`p50/p95/p99`) + EWMA + one-sided CUSUM drift detector (`internal/stats`) |
| **Upstream Caller Blame Storms** | Latency alerts page `api-gateway` or `checkout-service` | Exact DAG critical-path extraction & child-interval-union **exclusive self-time** (`internal/rca`), ranking the true leaf culprit `#1` |
| **Blindness to LLM / Agent Bottlenecks** | Treats LLM calls as opaque HTTP spans | Native `gen_ai.*` parsing (`internal/genai`): TTFT prefill vs. decode ms/token, token budget violations, estimated micro-USD cost, and tool-call retry loops |

---

## System Architecture

```mermaid
flowchart LR
    SDK["OTel SDKs / 8-Service + AI Mesh"] -->|"OTLP gRPC :4317 / HTTP :4318"| ING["Pooled OTLP Receiver + RingBuffer"]
    ING -->|"SHED_HEALTHY_FIRST"| BUF["64-Shard Lock-Striped TraceBuffer (Max 128MB)"]
    BUF -->|"Root Grace / TTL Drain"| SMP["Two-Tier Adaptive Tail Sampler"]
    SMP <-->|"P99 / EWMA / CUSUM"| STATS["Streaming Baseline Tracker"]
    SMP -->|"Tier-1 Anomalies"| RCA["DAG Critical-Path & Incident Aggregator"]
    SMP -->|"Retained SpanRecords"| CH["ClickHouse Native Batch Writer / MemoryStore"]
    CH --> API["HTTP Query API :8080 + Live Web Explorer"]
    RCA --> API
```

---

## Measured Verification & Benchmark Highlights

All results below were measured directly on `windows/amd64` (AMD Ryzen 7 7840HS, Go 1.27.4):

### 1. Pooled vs. Naive OTLP Span Decoding (`go test "-bench=." -benchmem ./internal/ingest`)
| Implementation | Latency (`ns/op`) | Memory (`B/op`) | Allocations (`allocs/op`) |
| :--- | :---: | :---: | :---: |
| **TracePulse Pooled (`BenchmarkDecodePooled-16`)** | **30,680** | **0** | **0** |
| Naive Unpooled Baseline (`BenchmarkDecodeNaive-16`) | 64,589 | 55,552 | 705 |

### 2. Sustained & Burst OTLP/gRPC Throughput (`cmd/loadgen`)
| Load Profile | Achieved Throughput | RPC p50 / p99 Latency | Heap Alloc / Sys | GC Pauses | Storage Savings |
| :--- | :---: | :---: | :---: | :---: | :---: |
| **55K Target (8s sustained)** | **54,288 spans/sec** | **0.98 ms / 2.38 ms** | **28.4 MB / 68.8 MB** | 7.05 ms (26 GCs) | **98.22%** |
| **120K Target (4s burst)** | **116,902 spans/sec** | **1.71 ms / 7.12 ms** | **69.2 MB / 110.2 MB** | 12.94 ms (38 GCs) | **98.88%** |

### 3. 5-Scenario Scripted Fault-Injection & RCA Evaluation (`benchmarks/fault_eval`)
| Scenario | Expected Leaf Culprit | Predicted #1 Culprit | Anomaly Type | TracePulse Fault Recall | 5% Head-Sampling Recall |
| :--- | :--- | :--- | :--- | :---: | :---: |
| `db_latency_spike` | `inventory-db` | `inventory-db` (OK) | `LATENCY_SPIKE` | **100%** (25/25) | 4% |
| `payment_error_burst` | `payment-service` | `payment-service` (OK) | `ERROR_BURST` | **100%** (11/11) | 0% |
| `retry_storm` | `payment-service` | `payment-service` (OK) | `RETRY_STORM` | **100%** (25/25) | 8% |
| `cascading_timeout` | `inventory-db` | `inventory-db` (OK) | `ERROR_BURST` | **100%** (25/25) | 4% |
| `genai_prefill_stall` | `ai-advisor` | `ai-advisor` (OK) | `GENAI_STALL` | **100%** (25/25) | 4% |
| **Overall** | **5 / 5** | **100% Top-1 Precision** | — | **100% (111/111)** | **4.50%** |

Combined mixed-traffic replay (`3,230` spans evaluated, `181` spans retained): **94.4% storage volume reduction**.

---

## Quickstart

```bash
# 1. Run unit & concurrency race-detector tests
make test-race

# 2. Run pooled vs. naive ingestion microbenchmarks
make bench

# 3. Run the 5-scenario scripted fault-injection & RCA evaluation
make fault-eval

# 4. Run TracePulse standalone (MemoryStore) + open Live Web Explorer at http://localhost:8080
go run ./cmd/tracepulse --storage=memory --max-buffer-mb=128

# 5. Or launch full stack (ClickHouse + TracePulse + 8-service Testbed + Prometheus) via Docker Compose
make up

# 6. Validate Kubernetes Kustomize manifests
kubectl kustomize deploy/k8s
```

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md), [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md), and [docs/BENCHMARKS.md](docs/BENCHMARKS.md) for deep dives.
