# TracePulse Benchmarks, Profiling & Limitations

## Environment
- **OS / Arch**: `windows/amd64`
- **CPU**: AMD Ryzen 7 7840HS w/ Radeon 780M Graphics (16 logical cores)
- **Go**: `go1.27.4`
- **Artifacts**: Saved under [benchmarks/results/](file:///c:/Users/chiranth/Downloads/over/benchmarks/results/pprof_summary.md)

## 1. Pooled vs. Naive OTLP Decode (`go test "-bench=." -benchmem ./internal/ingest`)
- `BenchmarkDecodePooled-16`: `30,680 ns/op`, **`0 B/op`**, **`0 allocs/op`** (100 spans/batch)
- `BenchmarkDecodeNaive-16`: `64,589 ns/op`, `55,552 B/op`, `705 allocs/op`

## 2. Sustained & Burst OTLP/gRPC Load (`cmd/loadgen`)
- **Sustained (55K target, 8s)**: `54,288 spans/sec`, `0` shed, RPC `p50=0.982 ms`, `p95=1.653 ms`, `p99=2.376 ms`, `HeapAlloc=28.42 MB`, `Sys=68.78 MB`, `26` GCs (`7.05 ms` total pause), `98.22%` storage savings.
- **Burst (120K target, 4s)**: `116,902 spans/sec`, `0` shed, RPC `p50=1.706 ms`, `p95=3.591 ms`, `p99=7.124 ms`, `HeapAlloc=69.21 MB`, `Sys=110.18 MB`, `38` GCs (`12.94 ms` total pause), `98.88%` storage savings.

## 3. `pprof` Analysis Under 54K+ spans/sec Load
- **CPU (`benchmarks/results/cpu.pprof`)**: Dominated by protobuf wire unmarshaling (`unmarshalPointerEager` 25.0% cum) and Go channel scheduling (`runtime.selectgo` 28.7% cum).
- **Heap (`benchmarks/results/heap.pprof`)**: Total `inuse_space` was `37.49 MB`, with `50.55%` (`18.95 MB`) held in the reusable `sync.Pool` (`internal/model.init.func1`).

## 4. Honest Limitations & Production Scaling Notes
1. **Multi-Replica Consistent-Hash Routing**: Tail-based sampling requires all spans of a `trace_id` to land on the same `TraceBuffer` instance. When scaling `tracepulse` beyond 1 replica via HPA, deploy a stateless L7/OTLP-aware consistent-hashing load-balancer (keyed on `trace_id`) in front of the `tracepulse` pods.
2. **Sandbox Validation Scope**: Docker Desktop daemon and a local Kubernetes cluster (`kind`) were not running in this environment; ClickHouse DDL/batching and Kubernetes Kustomize rendering (`kubectl kustomize deploy/k8s` -> 4,579 bytes) were verified, while live ClickHouse compression ratio (`system.parts`) requires a running ClickHouse container (`make up`).
