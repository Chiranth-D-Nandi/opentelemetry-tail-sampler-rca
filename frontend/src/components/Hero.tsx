import React from "react";

export function Hero() {
  return (
    <section className="section">
      <div className="container hero-grid">
        <div className="hero-copy">
          <p className="eyebrow">Distributed systems, Go, OpenTelemetry, ClickHouse</p>
          <h1 className="hero-h1">I build systems that explain their own failures.</h1>
          <p className="hero-tech">
            TracePulse is a Go engine that ingests OpenTelemetry spans, retains the traces that
            prove a fault, and names the leaf service responsible rather than the gateway that
            observed the timeout.
          </p>
          <p className="hero-plain">
            When a checkout request fails, dozens of services point at each other. TracePulse keeps
            the useful evidence and shows which service actually broke.
          </p>
          <div className="cta-row">
            <a href="#console" className="btn btn-primary">
              Run a fault
            </a>
            <a href="#notes" className="btn">
              How it works
            </a>
          </div>
        </div>

        <aside className="hero-proof card proof-card" aria-label="Measured repository benchmarks">
          <h2 className="proof-card-title">Measured, not asserted</h2>
          <div className="proof-row">
            <span className="proof-num">111 / 111</span>
            <span className="proof-desc">Top-1 RCA across five scripted fault scenarios</span>
          </div>
          <div className="proof-row">
            <span className="proof-num">94.4%</span>
            <span className="proof-desc">Storage reduction on combined mixed-traffic replay</span>
          </div>
          <div className="proof-row">
            <span className="proof-num">0 allocs/op</span>
            <span className="proof-desc">Pooled OTLP span decode (BenchmarkDecodePooled)</span>
          </div>
          <p className="proof-caption">
            Repo benchmarks, AMD Ryzen 7 7840HS, Go 1.27.4 (docs/BENCHMARKS.md)
          </p>
        </aside>
      </div>
    </section>
  );
}
