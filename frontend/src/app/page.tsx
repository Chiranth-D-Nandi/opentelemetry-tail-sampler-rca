"use client";

import React from "react";
import { Console } from "@/components/Console";
import { Footer } from "@/components/Footer";
import { Header } from "@/components/Header";
import { HeroMetrics } from "@/components/HeroMetrics";

export default function HomePage() {
  return (
    <>
      <Header />
      <main>
        <section className="section">
          <div className="container first-screen-grid">
            <HeroMetrics />
            <Console />
          </div>
        </section>

        <section className="section notes-row-section">
          <div className="container notes-grid">
            <details id="engineering-notes" className="card notes-details">
              <summary className="notes-summary">Engineering notes</summary>
              <table className="tradeoff-table" style={{ marginTop: 12 }}>
                <tbody>
                  <tr>
                    <td>
                      <strong>Memory bounds before throughput</strong>
                    </td>
                    <td>
                      Incoming OTLP protobuf spans are decoded into fixed-layout,{" "}
                      <code>sync.Pool</code>-recycled structs (<code>[16]byte</code> TraceID,{" "}
                      <code>[8]byte</code> SpanID/ParentSpanID, interned <code>uint32</code> string
                      IDs across 64 lock-striped shards, and an inline <code>[8]Attr</code> array),
                      achieving <code>0 B/op</code> and <code>0 allocs/op</code> in{" "}
                      <code>BenchmarkDecodePooled</code>. The bounded <code>RingBuffer</code>{" "}
                      reserves 12.5% capacity for priority lanes (<code>SHED_HEALTHY_FIRST</code>),
                      and the 64-shard <code>TraceBuffer</code> enforces its hard byte watermark by
                      evicting the oldest healthy traces first while preserving error,
                      force-sampled, and GenAI-anomalous traces.
                    </td>
                  </tr>
                  <tr>
                    <td>
                      <strong>Adaptive per-(service, operation) baselines</strong>
                    </td>
                    <td>
                      Static millisecond thresholds rot as traffic patterns and hardware change.
                      Each <code>(service, operation)</code> maintains a 64-bucket logarithmic
                      histogram (<code>0.01 ms</code> to <code>21,000 ms</code>, <code>1.26x</code>{" "}
                      growth, <code>0.5x</code> exponential decay every 512 samples) paired with an
                      EWMA (<code>alpha=0.05</code>) and a one-sided CUSUM drift detector (slack{" "}
                      <code>k=0.5 sigma</code>, alarm <code>h=4.5 sigma</code>, cap{" "}
                      <code>12 sigma</code>). Tier-1 latency-tail and CUSUM-drift traces are
                      excluded from baseline updates so a prolonged outage cannot poison p99 and
                      mask ongoing fault traces.
                    </td>
                  </tr>
                  <tr>
                    <td>
                      <strong>Critical-path DAG and exclusive self-time RCA</strong>
                    </td>
                    <td>
                      Paging the API gateway or upstream callers hides the actual bottleneck. For
                      every retained trace, the engine builds a parent-child DAG, clamps child
                      clock skew into parent <code>[effStart, effEnd]</code> bounds, promotes
                      orphan spans to independent roots, computes exclusive self-time via sorted
                      child interval-union subtraction (excluding non-blocking parallel fan-out),
                      and walks backward from root completion along the latest-finishing blocking
                      chain. The sliding-window incident aggregator ranks culprits by{" "}
                      <code>selfShare * (1 + zScore) + leafErrRate*2.5 + retryRate*1.8 + genAIRate*1.5</code>.
                    </td>
                  </tr>
                  <tr>
                    <td>
                      <strong>Two-tier tail sampling and LLM span semantics</strong>
                    </td>
                    <td>
                      Full retention inflates storage cost without adding diagnostic signal, while
                      head sampling drops rare faults. Tier-1 retains 100% of errors, HTTP 5xx,
                      dynamic latency tails (<code>max(p99 * 1.5, 100ms)</code>), CUSUM drift,
                      structural anomalies (repeated child ops <code>&gt;= 4</code> or span count{" "}
                      <code>&gt; 3x</code> baseline), and <code>gen_ai.*</code> anomalies (TTFT
                      prefill stall <code>&gt;= 60%</code> of LLM duration and{" "}
                      <code>&gt;= 400 ms</code>, token budget violations, or agent tool-call retry
                      loops). Tier-2 samples healthy baseline traces deterministically via{" "}
                      <code>xxhash(traceID)</code> with an adaptive rate controller bounded by{" "}
                      <code>TargetSpansPerSec</code>.
                    </td>
                  </tr>
                  <tr>
                    <td>
                      <strong>Assembly window, ClickHouse codecs, and scaling constraint</strong>
                    </td>
                    <td>
                      Tail sampling requires all spans of a trace before deciding. The buffer
                      drains either at the TTL assembly window (<code>5s</code>) or{" "}
                      <code>500ms</code> after root-span arrival (<code>root-grace</code>), and
                      forces a full drain on <code>SIGTERM</code>. Persisted spans land in
                      ClickHouse <code>MergeTree</code> ordered by{" "}
                      <code>(service_name, operation_name, toStartOfHour(start_time), start_time, trace_id)</code>{" "}
                      with <code>LowCardinality(String)</code>, <code>Delta(8)+ZSTD(3)</code>{" "}
                      codecs, a <code>bloom_filter(0.01)</code> skip index on <code>trace_id</code>,
                      and an <code>AggregatingMergeTree</code> 1-minute RED materialized view using{" "}
                      <code>SimpleAggregateFunction(sum, UInt64)</code>. Because assembly state is
                      process-local, HPA stays constrained to 1 replica until consistent{" "}
                      <code>trace_id</code>-aware L7 routing is placed in front of pods.
                    </td>
                  </tr>
                </tbody>
              </table>
            </details>

            <div className="card scope-card">
              <h2 className="panel-title">Scope and verification</h2>
              <p className="scope-text">
                Faults are scripted into a test mesh. Ingestion, sampling, storage, and RCA run
                through the real engine. Benchmarks quoted here were measured on AMD Ryzen 7 7840HS
                with Go 1.27.4, not on the deployment container.
              </p>
              <p className="scope-text">
                This page demonstrates project engineering evidence and is not a managed
                observability offering.
              </p>
            </div>
          </div>
        </section>
      </main>
      <Footer />
    </>
  );
}
