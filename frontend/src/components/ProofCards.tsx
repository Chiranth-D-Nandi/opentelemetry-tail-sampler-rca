import React from "react";

const CARDS = [
  {
    title: "Bounded under load",
    proof: "sync.Pool decode, SHED_HEALTHY_FIRST, 64-shard buffer with hard watermark, priority eviction.",
    plain: "Designs memory bounds before throughput.",
    href: "https://github.com/Chiranth-D-Nandi/opentelemetry-tail-sampler-rca/blob/main/docs/BENCHMARKS.md",
    linkLabel: "docs/BENCHMARKS.md",
  },
  {
    title: "Keep signal, drop noise",
    proof: "Per-(service, operation) log-histogram with EWMA and CUSUM; two-tier adaptive tail sampling.",
    plain: "Keeps the small fraction of traces that matter and explains why.",
    href: "https://github.com/Chiranth-D-Nandi/opentelemetry-tail-sampler-rca/blob/main/docs/ARCHITECTURE.md",
    linkLabel: "docs/ARCHITECTURE.md",
  },
  {
    title: "Blame the right service",
    proof: "DAG critical path with exclusive self-time; 111/111 top-1 across scripted faults.",
    plain: "Turns traces into a defensible root-cause call.",
    href: "https://github.com/Chiranth-D-Nandi/opentelemetry-tail-sampler-rca/tree/main/benchmarks/fault_eval",
    linkLabel: "benchmarks/fault_eval",
  },
];

export function ProofCards() {
  return (
    <section id="notes" className="section">
      <div className="container">
        <h2 className="section-h2">What the review points to.</h2>
        <p className="section-sub">The same project, read as evidence for hiring.</p>
        <div className="three-grid">
          {CARDS.map((card) => (
            <article key={card.title} className="card evidence-card">
              <div>
                <h3>{card.title}</h3>
                <p className="evidence-proof" style={{ marginTop: 10 }}>
                  {card.proof}
                </p>
                <p className="evidence-plain" style={{ marginTop: 10 }}>
                  {card.plain}
                </p>
              </div>
              <a
                href={card.href}
                target="_blank"
                rel="noopener noreferrer"
                className="text-link"
              >
                {card.linkLabel}
              </a>
            </article>
          ))}
        </div>
      </div>
    </section>
  );
}
