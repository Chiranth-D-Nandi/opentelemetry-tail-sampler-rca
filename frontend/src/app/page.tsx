import React from "react";
import { Console } from "@/components/Console";
import { Footer } from "@/components/Footer";
import { Header } from "@/components/Header";
import { Hero } from "@/components/Hero";
import { ProofCards } from "@/components/ProofCards";
import { ProofStrip } from "@/components/ProofStrip";
import { Tradeoffs } from "@/components/Tradeoffs";

export default function HomePage() {
  return (
    <>
      <Header />
      <main>
        <Hero />
        <ProofStrip />
        <Console />
        <ProofCards />
        <Tradeoffs />

        <section className="section-tight">
          <div className="container">
            <p className="scope-line">
              Faults are scripted and traffic is simulated; measurements cited from the repo were
              run on dedicated hardware. The engine path — ingest, sample, store, diagnose — is
              real.
            </p>
          </div>
        </section>

        <section className="section-tight">
          <div className="container cta-strip">
            <h2 className="section-h2" style={{ fontSize: 20 }}>
              Want the code, not the claim?
            </h2>
            <div className="cta-row">
              <a
                href="https://github.com/Chiranth-D-Nandi/opentelemetry-tail-sampler-rca#readme"
                target="_blank"
                rel="noopener noreferrer"
                className="btn"
              >
                Read the README
              </a>
              <a
                href="https://chiranth-nandi.vercel.app"
                target="_blank"
                rel="noopener noreferrer"
                className="btn btn-primary"
              >
                View my portfolio
              </a>
            </div>
          </div>
        </section>
      </main>
      <Footer />
    </>
  );
}
