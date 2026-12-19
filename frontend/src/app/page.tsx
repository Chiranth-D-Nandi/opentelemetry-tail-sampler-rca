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
                    <td>Memory is bounded before throughput</td>
                    <td>so healthy traces are evicted first.</td>
                  </tr>
                  <tr>
                    <td>Static thresholds rot</td>
                    <td>so baselines are learned per service and operation with EWMA and CUSUM.</td>
                  </tr>
                  <tr>
                    <td>Caller blame pages the gateway</td>
                    <td>so the engine ranks leaf services by exclusive self-time.</td>
                  </tr>
                  <tr>
                    <td>Full retention is cost without signal</td>
                    <td>so Tier-1 keeps anomalies and Tier-2 samples the baseline.</td>
                  </tr>
                  <tr>
                    <td>Tail sampling needs complete traces</td>
                    <td>so the assembly buffer uses root grace and TTL drain.</td>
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
