import React from "react";

const ROWS = [
  [
    "Memory is bounded before throughput",
    "Healthy spans are evicted first; errors are not.",
  ],
  [
    "Static millisecond thresholds rot",
    "Baselines are learned per (service, operation) with EWMA and CUSUM.",
  ],
  [
    "Blaming the caller wakes the wrong team",
    "Rank leaves by exclusive self-time on the critical path, not tree depth.",
  ],
  [
    "Full retention is cost without signal",
    "Tier 1 keeps anomalies; Tier 2 samples the baseline deterministically.",
  ],
  [
    "Tail sampling needs every span of a trace",
    "Sharded assembly uses root-grace early flush and TTL drain.",
  ],
];

export function Tradeoffs() {
  return (
    <section className="section">
      <div className="container">
        <h2 className="section-h2">The trade-offs I chose.</h2>
        <p className="section-sub">Key architectural constraints and why each choice was made.</p>
        <table className="tradeoff-table">
          <tbody>
            {ROWS.map(([left, right]) => (
              <tr key={left}>
                <td>{left}</td>
                <td>{right}</td>
              </tr>
            ))}
          </tbody>
        </table>
        <p className="proof-caption" style={{ borderTop: "none", paddingTop: 10 }}>
          Source: docs/ARCHITECTURE.md and internal/{`{ingest,sampler,stats,rca,storage}`}
        </p>
      </div>
    </section>
  );
}
