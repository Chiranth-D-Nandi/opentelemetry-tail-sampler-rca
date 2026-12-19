import React from "react";

export function Footer() {
  return (
    <footer className="site-footer">
      <div className="container">
        <div className="footer-top">
          <div>
            <strong style={{ color: "var(--ink)" }}>TracePulse</strong> — a Go systems project by
            Chiranth D Nandi.{" "}
            <span>TracePulse is a project proof, not a hosted observability product.</span>
          </div>
          <div className="mono" style={{ fontSize: 11 }}>
            <a
              href="https://github.com/Chiranth-D-Nandi/opentelemetry-tail-sampler-rca"
              target="_blank"
              rel="noopener noreferrer"
              className="text-link"
            >
              github.com/Chiranth-D-Nandi/opentelemetry-tail-sampler-rca
            </a>{" "}
            · Apache-2.0 · &copy; 2026
          </div>
        </div>
        <div className="footer-links">
          <a href="https://finance-graph-rag.vercel.app" target="_blank" rel="noopener noreferrer">
            finance-graph-rag.vercel.app
          </a>
          <a href="https://pypi.org/project/llm-supply-sec" target="_blank" rel="noopener noreferrer">
            pypi.org/project/llm-supply-sec
          </a>
          <a href="https://n8n-content-engine.vercel.app" target="_blank" rel="noopener noreferrer">
            n8n-content-engine.vercel.app
          </a>
          <a href="https://chiranth-nandi.vercel.app" target="_blank" rel="noopener noreferrer">
            chiranth-nandi.vercel.app
          </a>
        </div>
      </div>
    </footer>
  );
}
