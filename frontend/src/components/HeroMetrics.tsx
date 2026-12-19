import React from "react";

export function HeroMetrics() {
  return (
    <div className="left-col">
      <p className="descriptor">
        Two-tier adaptive tail sampling and DAG critical-path RCA for OpenTelemetry traces, backed
        by Go and ClickHouse.
      </p>
      <p className="plain-sub">
        When checkout calls payment, inventory, postgres, and an AI advisor, the engine keeps the
        traces that prove the fault and drops healthy baseline traffic deterministically.
      </p>
      <p className="source-line">
        Source:{" "}
        <a
          href="https://github.com/Chiranth-D-Nandi/opentelemetry-tail-sampler-rca"
          target="_blank"
          rel="noopener noreferrer"
          className="text-link"
        >
          github.com/Chiranth-D-Nandi/opentelemetry-tail-sampler-rca
        </a>{" "}
        and Benchmarks:{" "}
        <a
          href="https://github.com/Chiranth-D-Nandi/opentelemetry-tail-sampler-rca/blob/main/docs/BENCHMARKS.md"
          target="_blank"
          rel="noopener noreferrer"
          className="text-link"
        >
          docs/BENCHMARKS.md
        </a>
      </p>

      <div className="metrics-grid" aria-label="Measured repository benchmarks">
        <div className="metric-cell">
          <div className="metric-val">111/111</div>
          <div className="metric-label">Top-1 in five fault scenarios</div>
        </div>
        <div className="metric-cell">
          <div className="metric-val">116,902 spans/s</div>
          <div className="metric-label">burst OTLP/gRPC (RPC p99 7.12 ms)</div>
        </div>
        <div className="metric-cell">
          <div className="metric-val">0 allocs/op</div>
          <div className="metric-label">pooled OTLP span decode</div>
        </div>
        <div className="metric-cell">
          <div className="metric-val">94.4%</div>
          <div className="metric-label">storage reduction on combined mixed-traffic replay</div>
        </div>
      </div>

      <div className="cta-row">
        <a href="#console" className="btn btn-primary">
          Run fault
        </a>
        <a href="#engineering-notes" className="btn btn-ghost">
          Engineering notes
        </a>
      </div>
    </div>
  );
}
