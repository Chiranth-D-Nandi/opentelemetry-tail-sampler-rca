import React from "react";

export function HeroMetrics() {
  return (
    <div className="left-col">
      <p className="descriptor">
        Two-tier adaptive tail sampling and DAG critical-path RCA for OpenTelemetry traces, backed
        by Go and ClickHouse.
      </p>
      <p className="plain-sub">
        When checkout calls payment, inventory, postgres, and an LLM advisor, the engine keeps the
        traces that prove the fault and drops healthy baseline traffic deterministically.
      </p>
      <p className="source-line">
        <a
          href="https://github.com/Chiranth-D-Nandi/opentelemetry-tail-sampler-rca"
          target="_blank"
          rel="noopener noreferrer"
          className="text-link"
          style={{ display: "inline-flex", alignItems: "center", gap: 5 }}
        >
          <svg width="13" height="13" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
            <path d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27s1.36.09 2 .27c1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.01 8.01 0 0 0 16 8c0-4.42-3.58-8-8-8Z" />
          </svg>
          GitHub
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
