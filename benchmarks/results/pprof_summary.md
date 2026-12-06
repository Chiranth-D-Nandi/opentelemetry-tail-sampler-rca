# TracePulse pprof Analysis (Under 55,000+ spans/sec OTLP gRPC Load)

## CPU Profile (`go tool pprof -top benchmarks/results/cpu.pprof`)
```nFile: tracepulse.exe
Build ID: C:\Users\chiranth\Downloads\over\benchmarks\results\tracepulse.exe2026-12-07 00:08:45.4066808 +0530 IST
Type: cpu
Time: 2026-12-07 00:08:51 IST
Duration: 8s, Total samples = 5120ms (63.99%)
Showing nodes accounting for 2770ms, 54.10% of 5120ms total
Dropped 205 nodes (cum <= 25.60ms)
Showing top 15 nodes out of 184
      flat  flat%   sum%        cum   cum%
    1130ms 22.07% 22.07%     1130ms 22.07%  runtime.semasleep
     250ms  4.88% 26.95%     1280ms 25.00%  google.golang.org/protobuf/internal/impl.(*MessageInfo).unmarshalPointerEager
     210ms  4.10% 31.05%      210ms  4.10%  runtime.procyieldAsm
     190ms  3.71% 34.77%      190ms  3.71%  runtime.cgocall
     170ms  3.32% 38.09%      170ms  3.32%  runtime.semawakeup
     110ms  2.15% 40.23%      110ms  2.15%  runtime.osyield.func1
     100ms  1.95% 42.19%      100ms  1.95%  internal/runtime/gc/scan.scanSpanPackedAVX512
     100ms  1.95% 44.14%     1420ms 27.73%  runtime.lock2
      90ms  1.76% 45.90%      110ms  2.15%  google.golang.org/protobuf/encoding/protowire.ConsumeBytes
      80ms  1.56% 47.46%       80ms  1.56%  internal/runtime/maps.ctrlGroup.matchH2
      80ms  1.56% 49.02%      410ms  8.01%  runtime.mallocgc
      70ms  1.37% 50.39%      310ms  6.05%  reflect.New
      70ms  1.37% 51.76%     1470ms 28.71%  runtime.selectgo
      60ms  1.17% 52.93%       60ms  1.17%  go.opentelemetry.io/proto/otlp/trace/v1.(*Span).GetTraceId
      60ms  1.17% 54.10%       80ms  1.56%  runtime.mallocgcSmallNoScanSC2
```

## Heap Profile (`go tool pprof -top benchmarks/results/heap.pprof`)
```nFile: tracepulse.exe
Build ID: C:\Users\chiranth\Downloads\over\benchmarks\results\tracepulse.exe2026-12-07 00:08:45.4066808 +0530 IST
Type: inuse_space
Time: 2026-12-07 00:08:59 IST
Showing nodes accounting for 37488.18kB, 100% of 37488.18kB total
Showing top 15 nodes out of 76
      flat  flat%   sum%        cum   cum%
18950.94kB 50.55% 50.55% 18950.94kB 50.55%  github.com/tracepulse/tracepulse/internal/model.init.func1
 4618.13kB 12.32% 62.87%  4618.13kB 12.32%  github.com/tracepulse/tracepulse/internal/storage.(*MemoryStore).EnqueueSpans
 2560.23kB  6.83% 69.70%  2560.23kB  6.83%  github.com/tracepulse/tracepulse/internal/sampler.(*TraceBuffer).Add
 2048.22kB  5.46% 75.16%  2048.22kB  5.46%  github.com/tracepulse/tracepulse/internal/ingest.(*RingBuffer).Pop
 1538.23kB  4.10% 79.27%  1538.23kB  4.10%  runtime.mallocgc
 1184.27kB  3.16% 82.43%  1184.27kB  3.16%  runtime/pprof.StartCPUProfile
 1072.75kB  2.86% 85.29%  1072.75kB  2.86%  github.com/tracepulse/tracepulse/internal/storage.NewMemoryStore
 1040.08kB  2.77% 88.06%  1040.08kB  2.77%  google.golang.org/grpc/internal/mem.(*sizedBufferPool).Get
 1024.18kB  2.73% 90.79%  1024.18kB  2.73%  reflect.unsafe_New
  768.26kB  2.05% 92.84%   768.26kB  2.05%  github.com/tracepulse/tracepulse/internal/ingest.NewRingBuffer
  578.66kB  1.54% 94.39%   578.66kB  1.54%  sync.(*poolChain).pushHead
  561.50kB  1.50% 95.88%   561.50kB  1.50%  github.com/tracepulse/tracepulse/internal/rca.NewIncidentAggregator
  518.65kB  1.38% 97.27%   518.65kB  1.38%  time.map.init.1
  512.05kB  1.37% 98.63%   512.05kB  1.37%  github.com/prometheus/client_golang/prometheus.(*goCollector).Describe
  512.02kB  1.37%   100%   512.02kB  1.37%  encoding/hex.EncodeToString
```

