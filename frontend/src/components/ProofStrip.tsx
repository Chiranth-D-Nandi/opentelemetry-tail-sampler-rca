import React from "react";

const CELLS = [
  { val: "116,902 spans/s", label: "burst OTLP/gRPC ingest", src: "load_burst.json" },
  { val: "p99 7.12 ms", label: "RPC latency at burst", src: "load_burst.json" },
  { val: "100%", label: "top-1 culprit precision, 5 scenarios", src: "fault_eval_results.json" },
  { val: "94.4%", label: "fewer stored spans vs 100% retention", src: "combined replay" },
];

export function ProofStrip() {
  return (
    <section className="section-tight" aria-label="Headline benchmark metrics">
      <div className="container">
        <div className="proof-strip">
          {CELLS.map((cell) => (
            <div key={cell.val} className="proof-cell">
              <div className="proof-cell-val">{cell.val}</div>
              <div className="proof-cell-label">{cell.label}</div>
              <div className="proof-cell-src">{cell.src}</div>
            </div>
          ))}
        </div>
      </div>
    </section>
  );
}
