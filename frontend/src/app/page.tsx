"use client";

import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { DEMO_MANIFEST } from "@/lib/manifest";
import { FAULT_EVAL_ARTIFACT } from "@/lib/faultArtifact";

const API_BASE =
  process.env.NEXT_PUBLIC_API_BASE_URL ||
  (process.env.NODE_ENV === "development" ? "http://localhost:8080" : "");

interface SamplingStatsResponse {
  ingest?: { ingested_spans?: number; shed_spans?: number; fill_ratio?: number };
  buffer?: { bytes?: number; active_traces?: number; evicted_traces?: number };
  sampling?: {
    total_spans_evaluated?: number;
    total_spans_retained?: number;
    effective_baseline_rate?: number;
    storage_savings_pct?: number;
    decision_counts?: Record<string, number>;
  };
  storage?: { backend?: string; compression_ratio?: number; stored_spans?: number };
  runtime?: { heap_alloc_mb?: number; sys_mb?: number; pause_total_ms?: number; num_gc?: number };
}

interface Incident {
  id: string;
  culprit_service: string;
  culprit_operation: string;
  anomaly_type: string;
  confidence_score: number;
  self_time_delta_ms: number;
  avg_critical_self_ms: number;
  error_rate: number;
  anomalous_trace_count: number;
  affected_upstream_services?: string[];
  sample_trace_ids?: string[];
}

interface TraceSummary {
  trace_id: string;
  root_service: string;
  root_operation: string;
  duration_ms: number;
  span_count: number;
  error_count: number;
  sampling_decision: string;
  gen_ai_model?: string;
}

interface SpanRecord {
  trace_id: string;
  span_id: string;
  parent_span_id?: string;
  service_name: string;
  operation_name: string;
  start_time_ns: number;
  end_time_ns: number;
  duration_ns: number;
  status_code: number;
  http_status_code?: number;
  sampling_decision: string;
  on_critical_path: boolean;
  exclusive_self_ns: number;
  gen_ai_system?: string;
  gen_ai_model?: string;
  gen_ai_input_tokens?: number;
  gen_ai_output_tokens?: number;
  gen_ai_ttft_ns?: number;
  gen_ai_decode_ns?: number;
  gen_ai_cost_micro_usd?: number;
}

function decisionGateNote(decision: string): string {
  switch (decision) {
    case "RETAIN_ERROR":
      return "Error status / HTTP 5xx";
    case "RETAIN_LATENCY_TAIL":
      return "> 1.5x dynamic p99";
    case "RETAIN_CUSUM_DRIFT":
      return "CUSUM drift alarm";
    case "RETAIN_STRUCTURAL_ANOMALY":
      return "Fan-out / retry > 3x";
    case "RETAIN_GENAI_ANOMALY":
      return "TTFT / tool-retry gate";
    case "SAMPLE_BASELINE":
      return "Tier-2 xxhash budget";
    default:
      return "Evaluated";
  }
}

export default function HomePage() {
  const [dark, setDark] = useState(() =>
    typeof document !== "undefined" &&
    document.documentElement.getAttribute("data-theme") === "dark"
  );
  const [drawerOpen, setDrawerOpen] = useState(false);

  const [loading, setLoading] = useState(true);
  const [coldWakeup, setColdWakeup] = useState(false);
  const [readOnly, setReadOnly] = useState(false);

  const [stats, setStats] = useState<SamplingStatsResponse | null>(null);
  const [spansPerSec, setSpansPerSec] = useState<number>(0);
  const prevIngestRef = useRef<{ count: number; ts: number } | null>(null);

  const [incidents, setIncidents] = useState<Incident[]>([]);
  const [traces, setTraces] = useState<TraceSummary[]>([]);
  const [selectedScenario, setSelectedScenario] = useState(DEMO_MANIFEST.scenarios[0].id);
  const [actionMsg, setActionMsg] = useState("");
  const [busyAction, setBusyAction] = useState(false);

  const [selectedTraceId, setSelectedTraceId] = useState("");
  const [selectedSpans, setSelectedSpans] = useState<SpanRecord[]>([]);
  const [svcFilter, setSvcFilter] = useState("");
  const [verdictFilter, setVerdictFilter] = useState("");
  const [expandedJsonId, setExpandedJsonId] = useState<string | null>(null);

  const [replayMode, setReplayMode] = useState<"head" | "tail">("tail");
  const drawerCloseBtnRef = useRef<HTMLButtonElement | null>(null);

  const toggleTheme = () => {
    const next = !dark;
    setDark(next);
    const val = next ? "dark" : "light";
    document.documentElement.setAttribute("data-theme", val);
    try {
      localStorage.setItem("tp-theme", val);
    } catch {
      // ignore storage errors
    }
  };

  useEffect(() => {
    if (!drawerOpen) return;
    drawerCloseBtnRef.current?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setDrawerOpen(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [drawerOpen]);

  const inspectTrace = useCallback(async (tid: string) => {
    if (!tid) return;
    setSelectedTraceId(tid);
    try {
      const r = await fetch(`${API_BASE}/api/v1/traces/${encodeURIComponent(tid)}`);
      if (!r.ok) return;
      const d = await r.json();
      setSelectedSpans(d.spans || []);
    } catch {
      // ignore
    }
  }, []);

  const pollAll = useCallback(async () => {
    try {
      const svcQ = encodeURIComponent(svcFilter.trim());
      const decQ = encodeURIComponent(verdictFilter.trim());
      const [rStats, rInc, rTraces] = await Promise.all([
        fetch(`${API_BASE}/api/v1/stats/sampling`),
        fetch(`${API_BASE}/api/v1/incidents`),
        fetch(`${API_BASE}/api/v1/traces?service=${svcQ}&sampling_decision=${decQ}&limit=25`),
      ]);
      if (!rStats.ok || !rInc.ok || !rTraces.ok) {
        throw new Error("backend waking");
      }
      const dStats: SamplingStatsResponse = await rStats.json();
      const dInc = await rInc.json();
      const dTraces = await rTraces.json();

      const now = Date.now();
      const totalIng = dStats.ingest?.ingested_spans ?? 0;
      if (prevIngestRef.current && now > prevIngestRef.current.ts) {
        const dt = (now - prevIngestRef.current.ts) / 1000;
        const delta = Math.max(0, totalIng - prevIngestRef.current.count);
        setSpansPerSec(Math.round(delta / dt));
      }
      prevIngestRef.current = { count: totalIng, ts: now };

      setStats(dStats);
      const incList: Incident[] = dInc.incidents || [];
      setIncidents(incList);
      const trList: TraceSummary[] = dTraces.traces || [];
      setTraces(trList);

      if (!selectedTraceId) {
        const firstTid = incList[0]?.sample_trace_ids?.[0] || trList[0]?.trace_id;
        if (firstTid) {
          void inspectTrace(firstTid);
        }
      }
      setColdWakeup(false);
      setLoading(false);
    } catch {
      setColdWakeup(true);
      setLoading(false);
    }
  }, [svcFilter, verdictFilter, selectedTraceId, inspectTrace]);

  useEffect(() => {
    void pollAll();
    const id = setInterval(() => void pollAll(), 2000);
    return () => clearInterval(id);
  }, [pollAll]);

  const handleChaos = async () => {
    setBusyAction(true);
    setActionMsg("Injecting chaos via OTLP...");
    try {
      const r = await fetch(`${API_BASE}/demo/chaos`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ scenario: selectedScenario }),
      });
      if (r.status === 403) {
        setReadOnly(true);
        setActionMsg("Read-only mode active (DEMO_READONLY=true). Feed stays live.");
      } else if (r.status === 429) {
        setActionMsg("Rate limit reached (10/hr/IP). Try again later.");
      } else if (r.ok) {
        setActionMsg(`Injected ${selectedScenario}, so the Incident feed will update within ~5-10s.`);
        setSelectedTraceId("");
      }
    } catch {
      setActionMsg("Backend unreachable; free-tier container may be waking up.");
    } finally {
      setBusyAction(false);
    }
  };

  const handleFlood = async () => {
    setBusyAction(true);
    setActionMsg("Firing 5s 10x overload burst...");
    try {
      const r = await fetch(`${API_BASE}/demo/flood`, { method: "POST" });
      if (r.status === 403) {
        setReadOnly(true);
        setActionMsg("Read-only mode active (DEMO_READONLY=true).");
      } else if (r.status === 429) {
        setActionMsg("Flood rate limit reached (10/hr/IP).");
      } else if (r.ok) {
        setActionMsg("Overload burst active (5s), keeping memory bounded by design.");
      }
    } catch {
      setActionMsg("Backend unreachable during flood trigger.");
    } finally {
      setBusyAction(false);
    }
  };

  const handleReset = async () => {
    setBusyAction(true);
    setActionMsg("Resetting demo ClickHouse tables & counters...");
    try {
      const r = await fetch(`${API_BASE}/demo/reset`, { method: "POST" });
      if (r.status === 429) {
        setActionMsg("Reset rate limit reached (10/hr/IP).");
      } else if (r.ok) {
        setSelectedTraceId("");
        setSelectedSpans([]);
        setActionMsg("Demo tables & RCA window reset.");
        void pollAll();
      }
    } catch {
      setActionMsg("Failed to reset demo data.");
    } finally {
      setBusyAction(false);
    }
  };

  const rankedCulprits = useMemo(() => {
    if (selectedSpans.length === 0) return [];
    const totalSelf = selectedSpans.reduce((acc, s) => acc + Math.max(0, s.exclusive_self_ns), 0) || 1;
    const bySvc = new Map<string, number>();
    for (const s of selectedSpans) {
      bySvc.set(s.service_name, (bySvc.get(s.service_name) || 0) + Math.max(0, s.exclusive_self_ns));
    }
    return [...bySvc.entries()]
      .map(([service, selfNs]) => ({ service, pct: (selfNs / totalSelf) * 100 }))
      .sort((a, b) => b.pct - a.pct)
      .slice(0, 4);
  }, [selectedSpans]);

  const genAISpans = useMemo(
    () => selectedSpans.filter((s) => s.gen_ai_model || s.service_name === "ai-advisor"),
    [selectedSpans]
  );

  const wfBounds = useMemo(() => {
    if (selectedSpans.length === 0) return { min: 0, total: 1 };
    const min = Math.min(...selectedSpans.map((s) => s.start_time_ns));
    const max = Math.max(...selectedSpans.map((s) => s.end_time_ns));
    return { min, total: Math.max(1, max - min) };
  }, [selectedSpans]);

  const evalSpans = stats?.sampling?.total_spans_evaluated ?? 0;
  const retSpans = stats?.sampling?.total_spans_retained ?? 0;
  const keptPct = evalSpans > 0 ? ((retSpans / evalSpans) * 100).toFixed(1) : "0.0";
  const bufMB = ((stats?.buffer?.bytes ?? 0) / (1024 * 1024)).toFixed(2);

  return (
    <div className="page-wrap">
      <header className="top-header">
        <a
          href="https://chiranth-nandi.vercel.app"
          target="_blank"
          rel="noopener noreferrer"
          className="brand-link"
        >
          <span className="brand-title">OpenTelemetry Tail Sampler &amp; Root-Cause Analysis</span>
          <span className="brand-sub">
            by Chiranth D Nandi (B.Tech CSE(AI&amp;ML&apos;2028))
            <svg
              width="12"
              height="12"
              viewBox="0 0 16 16"
              fill="none"
              aria-hidden="true"
            >
              <path
                d="M4.5 11.5L11.5 4.5M11.5 4.5H6M11.5 4.5V10"
                stroke="currentColor"
                strokeWidth="1.6"
                strokeLinecap="round"
                strokeLinejoin="round"
              />
            </svg>
          </span>
        </a>

        <button
          type="button"
          className="theme-btn"
          aria-label="Toggle dark mode"
          onClick={toggleTheme}
        >
          {dark ? (
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" aria-hidden="true">
              <circle cx="12" cy="12" r="4.5" stroke="currentColor" strokeWidth="1.8" />
              <path
                d="M12 2.5V5M12 19V21.5M4.9 4.9L6.7 6.7M17.3 17.3L19.1 19.1M2.5 12H5M19 12H21.5M4.9 19.1L6.7 17.3M17.3 6.7L19.1 4.9"
                stroke="currentColor"
                strokeWidth="1.8"
                strokeLinecap="round"
              />
            </svg>
          ) : (
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" aria-hidden="true">
              <path
                d="M20.3 14.5A8.5 8.5 0 0 1 9.5 3.7a8.5 8.5 0 1 0 10.8 10.8Z"
                stroke="currentColor"
                strokeWidth="1.8"
                strokeLinejoin="round"
              />
            </svg>
          )}
        </button>
      </header>

      <main>
        <section className="hero">
          <h1>Adaptive OpenTelemetry tail-sampling and critical-path RCA.</h1>
          <p className="hero-sub">
            A live microservice mesh under fault injection, paired with a Go engine that isolates the
            failing leaf service while dropping 90%+ of healthy baseline spans.
          </p>
          <p className="hero-tech">
            Go 1.26 zero-alloc OTLP ingest &middot; bounded ring buffer &middot; EWMA/CUSUM + 2-tier
            adaptive tail sampling &middot; DAG critical-path RCA &middot; GenAI-span aware &middot;
            ClickHouse OSS (single-node demo)
          </p>
          <div className="hero-ctas">
            <a href="#console" className="btn btn-accent">
              Break the mesh
            </a>
            <button type="button" className="btn" onClick={() => setDrawerOpen(true)}>
              How it works
            </button>
          </div>
        </section>

        <section id="console" className="console-card" aria-label="Interactive tail-sampling and RCA demo console">
          <div className="console-head">
            <span className="mesh-chip">mesh: {DEMO_MANIFEST.mesh_label}</span>
            <span className="storage-badge">{DEMO_MANIFEST.disclaimers.storage}</span>
          </div>

          <div className="honest-banner">{DEMO_MANIFEST.disclaimers.mesh}</div>

          {coldWakeup && (
            <div className="cold-banner" role="status">
              Free-tier container waking up (~30&ndash;60s cold start) or offline. Retrying live
              stream automatically...
            </div>
          )}

          {readOnly && (
            <div className="cold-banner" role="status">
              Demo is in read-only mode (DEMO_READONLY=true). Chaos and flood triggers are disabled;
              live feed remains active.
            </div>
          )}

          <div className="controls-row">
            <label htmlFor="chaos-select" className="sr-only" style={{ position: "absolute", width: 1, height: 1, overflow: "hidden" }}>
              Select chaos scenario
            </label>
            <select
              id="chaos-select"
              className="select-input"
              value={selectedScenario}
              onChange={(e) => setSelectedScenario(e.target.value)}
            >
              {DEMO_MANIFEST.scenarios.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.label}
                </option>
              ))}
            </select>
            <button type="button" className="btn btn-accent" disabled={busyAction} onClick={handleChaos}>
              Inject chaos
            </button>
            <button type="button" className="btn" disabled={busyAction} onClick={handleFlood}>
              Overload flood (5s)
            </button>
            <button type="button" className="btn" disabled={busyAction} onClick={handleReset}>
              Reset demo data
            </button>
            {actionMsg && <div className="feedback-line">{actionMsg}</div>}
          </div>

          <div className="stats-strip" aria-label="Live engine counters">
            <div className="stat-cell">
              <div className="stat-label">Spans / sec</div>
              <div className="stat-val">{spansPerSec}</div>
              <div className="stat-sub">shed: {stats?.ingest?.shed_spans ?? 0}</div>
            </div>
            <div className="stat-cell">
              <div className="stat-label">Kept / Dropped</div>
              <div className="stat-val">{keptPct}%</div>
              <div className="stat-sub">{retSpans} / {evalSpans}</div>
            </div>
            <div className="stat-cell">
              <div className="stat-label">Storage Saved</div>
              <div className="stat-val">{(stats?.sampling?.storage_savings_pct ?? 0).toFixed(1)}%</div>
              <div className="stat-sub">vs 100% retain</div>
            </div>
            <div className="stat-cell">
              <div className="stat-label">Buffer / Cap</div>
              <div className="stat-val">{bufMB} MB</div>
              <div className="stat-sub">cap {DEMO_MANIFEST.max_buffer_mb} MB (bounded)</div>
            </div>
            <div className="stat-cell">
              <div className="stat-label">GC Pause Total</div>
              <div className="stat-val">{(stats?.runtime?.pause_total_ms ?? 0).toFixed(1)} ms</div>
              <div className="stat-sub">GCs: {stats?.runtime?.num_gc ?? 0}</div>
            </div>
          </div>

          {/* Incident Feed */}
          <div className="console-section">
            <div className="sec-head">
              <h2 className="sec-title">Incident feed (2s poll)</h2>
              <span className="sec-sub">Click an incident to inspect critical-path waterfall</span>
            </div>
            {loading ? (
              <div className="skeleton" aria-label="Loading live feed" />
            ) : incidents.length === 0 ? (
              <div className="sec-sub">
                Healthy baseline running. Inject chaos above to trigger critical-path RCA within ~5&ndash;10s.
              </div>
            ) : (
              <div className="incident-list">
                {incidents.slice(0, 5).map((inc) => {
                  const sampleTid = inc.sample_trace_ids?.[0] || "";
                  return (
                    <button
                      type="button"
                      key={inc.id}
                      className={`incident-item ${sampleTid === selectedTraceId ? "selected" : ""}`}
                      onClick={() => sampleTid && inspectTrace(sampleTid)}
                    >
                      <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
                        <span className={`sev-chip ${inc.anomaly_type === "GENAI_STALL" ? "warn" : ""}`}>
                          {inc.anomaly_type}
                        </span>
                        <strong>{inc.culprit_service}</strong>
                        <span className="mono" style={{ color: "var(--muted)" }}>
                          {inc.culprit_operation}
                        </span>
                      </div>
                      <div className="mono" style={{ color: "var(--ink-2)" }}>
                        +{inc.self_time_delta_ms.toFixed(1)} ms &middot; {inc.anomalous_trace_count} traces
                      </div>
                    </button>
                  );
                })}
              </div>
            )}
          </div>

          {/* Ranked Culprits + Waterfall */}
          <div className="console-section">
            <div className="sec-head">
              <h3 className="panel-title">Span Waterfall for <span className="mono">{selectedTraceId}</span></h3>
              {selectedTraceId && <span className="mono" style={{ color: "var(--muted)" }}>{selectedTraceId}</span>}
            </div>
            {rankedCulprits.length > 0 && (
              <div style={{ display: "flex", gap: 8, flexWrap: "wrap", marginBottom: 12 }}>
                {rankedCulprits.map((c, idx) => (
                  <span key={c.service} className="mono" style={{ fontSize: 12 }}>
                    <strong>{idx + 1}. {c.service}</strong> {c.pct.toFixed(1)}%
                    {idx > 0 && <span className="victim-tag" style={{ marginLeft: 4 }}>innocent upstream victim</span>}
                  </span>
                ))}
              </div>
            )}
            {selectedSpans.length === 0 ? (
              <div className="sec-sub">Select an incident or trace row to inspect span critical path.</div>
            ) : (
              <div>
                {selectedSpans.map((sp) => {
                  const left = ((sp.start_time_ns - wfBounds.min) / wfBounds.total) * 100;
                  const width = Math.max(1, (sp.duration_ns / wfBounds.total) * 100);
                  const isErr = sp.status_code === 2 || (sp.http_status_code ?? 0) >= 500;
                  return (
                    <div key={sp.span_id} className="wf-row">
                      <div style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                        <strong>{sp.service_name}</strong>{" "}
                        <span className="mono" style={{ color: "var(--muted)" }}>{sp.operation_name}</span>
                      </div>
                      <div className="wf-track">
                        <div
                          className={`wf-bar ${isErr ? "err" : sp.on_critical_path ? "cp" : ""}`}
                          style={{ left: `${left}%`, width: `${width}%` }}
                        />
                      </div>
                      <div className="mono">{(sp.duration_ns / 1e6).toFixed(1)} ms</div>
                      <div className="mono wf-self" style={{ color: "var(--muted)" }}>
                        self {(sp.exclusive_self_ns / 1e6).toFixed(1)}ms
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </div>

          {/* GenAI Panel */}
          <div className="console-section">
            <div className="sec-head">
              <h2 className="sec-title">GenAI / LLM span telemetry (ai-advisor)</h2>
              <span className="sec-sub">TTFT prefill vs decode ms/token</span>
            </div>
            {genAISpans.length === 0 ? (
              <div className="sec-sub">
                Inject &ldquo;ai-advisor prefill stall (TTFT x4)&rdquo; or select an AI trace to inspect TTFT vs vector-DB retrieval.
              </div>
            ) : (
              <div className="replay-grid">
                {genAISpans.map((gs) => {
                  const ttftMs = (gs.gen_ai_ttft_ns ?? 0) / 1e6;
                  const decodeMs = (gs.gen_ai_decode_ns ?? 0) / 1e6;
                  const outTok = gs.gen_ai_output_tokens || 1;
                  const msPerTok = decodeMs > 0 ? (decodeMs / outTok).toFixed(2) : "0.00";
                  const costUsd = ((gs.gen_ai_cost_micro_usd ?? 0) / 1e6).toFixed(5);
                  const cause =
                    ttftMs >= 400
                      ? "Cause: LLM prefill stall (high TTFT)"
                      : gs.service_name === "vector-db"
                        ? "Vector-DB similarity retrieval"
                        : "Healthy LLM inference";
                  return (
                    <div key={gs.span_id} className="replay-box">
                      <div style={{ display: "flex", justifyContent: "space-between" }}>
                        <strong>{gs.service_name}</strong>
                        {gs.gen_ai_model && <span className="verdict-chip">{gs.gen_ai_model}</span>}
                      </div>
                      <div className="mono" style={{ marginTop: 6 }}>
                        TTFT: {ttftMs.toFixed(1)} ms &middot; Decode: {msPerTok} ms/tok
                      </div>
                      <div className="mono" style={{ color: "var(--muted)" }}>
                        Tokens: {gs.gen_ai_input_tokens ?? 0} in / {gs.gen_ai_output_tokens ?? 0} out &middot; est. ${costUsd}
                      </div>
                      <div style={{ marginTop: 4, fontSize: 12, color: "var(--ink-2)" }}>{cause}</div>
                    </div>
                  );
                })}
              </div>
            )}
          </div>

          {/* Head vs Tail Replay Toggle (committed artifact) */}
          <div className="console-section">
            <div className="sec-head">
              <div>
                <h2 className="sec-title">Head-vs-tail replay (replayed artifact)</h2>
                <span className="sec-sub">
                  Committed repo benchmark (benchmarks/results/fault_eval_results.json) with identical fault traces replayed
                </span>
              </div>
              <div style={{ display: "flex", gap: 6 }}>
                <button
                  type="button"
                  className={`btn ${replayMode === "head" ? "btn-accent" : ""}`}
                  onClick={() => setReplayMode("head")}
                >
                  5% Head-Sampling
                </button>
                <button
                  type="button"
                  className={`btn ${replayMode === "tail" ? "btn-accent" : ""}`}
                  onClick={() => setReplayMode("tail")}
                >
                  Adaptive Tail-Sampling
                </button>
              </div>
            </div>
            <div className="replay-grid">
              {FAULT_EVAL_ARTIFACT.scenarios.map((sc) => (
                <div key={sc.scenario} className="replay-box">
                  <div className="mono" style={{ fontWeight: 700 }}>{sc.scenario}</div>
                  <div className="mono" style={{ marginTop: 4 }}>
                    {replayMode === "head"
                      ? `Kept: ${Math.round((sc.head_5pct_recall_pct / 100) * sc.faulty_traces_injected)}/${sc.faulty_traces_injected} (${sc.head_5pct_recall_pct}%)`
                      : `Kept: ${sc.faulty_traces_retained}/${sc.faulty_traces_injected} (${sc.fault_recall_pct}%)`}
                  </div>
                  <div style={{ fontSize: 12, color: "var(--muted)" }}>
                    Culprit: {sc.predicted_top1_culprit} ({sc.anomaly_type})
                  </div>
                </div>
              ))}
            </div>
          </div>

          {/* Trace Search & Sampling Verdicts */}
          <div className="console-section">
            <div className="sec-head">
              <h2 className="sec-title">Trace search &amp; sampling verdicts</h2>
              <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
                <input
                  className="text-input"
                  placeholder="Filter service..."
                  value={svcFilter}
                  onChange={(e) => setSvcFilter(e.target.value)}
                />
                <select
                  className="select-input"
                  value={verdictFilter}
                  onChange={(e) => setVerdictFilter(e.target.value)}
                >
                  <option value="">All verdicts</option>
                  <option value="RETAIN_ERROR">RETAIN_ERROR</option>
                  <option value="RETAIN_LATENCY_TAIL">RETAIN_LATENCY_TAIL</option>
                  <option value="RETAIN_CUSUM_DRIFT">RETAIN_CUSUM_DRIFT</option>
                  <option value="RETAIN_STRUCTURAL_ANOMALY">RETAIN_STRUCTURAL_ANOMALY</option>
                  <option value="RETAIN_GENAI_ANOMALY">RETAIN_GENAI_ANOMALY</option>
                  <option value="SAMPLE_BASELINE">SAMPLE_BASELINE</option>
                </select>
              </div>
            </div>

            <div className="trace-table-wrap">
              <table>
                <thead>
                  <tr>
                    <th>Trace ID</th>
                    <th>Root Service</th>
                    <th>Duration</th>
                    <th>Sampling Verdict</th>
                    <th>Gate Triggered</th>
                    <th>JSON</th>
                  </tr>
                </thead>
                <tbody>
                  {traces.slice(0, 10).map((t) => (
                    <React.Fragment key={t.trace_id}>
                      <tr>
                        <td className="mono">
                          <button
                            type="button"
                            style={{ background: "none", border: "none", padding: 0, color: "var(--accent)", cursor: "pointer", font: "inherit" }}
                            onClick={() => inspectTrace(t.trace_id)}
                          >
                            {t.trace_id.slice(0, 14)}&hellip;
                          </button>
                        </td>
                        <td>{t.root_service}</td>
                        <td className="mono">{t.duration_ms.toFixed(1)} ms</td>
                        <td><span className="verdict-chip">{t.sampling_decision}</span></td>
                        <td className="mono" style={{ color: "var(--muted)" }}>{decisionGateNote(t.sampling_decision)}</td>
                        <td>
                          <button
                            type="button"
                            className="btn"
                            style={{ minHeight: 32, padding: "0 10px", fontSize: 12 }}
                            onClick={() => setExpandedJsonId(expandedJsonId === t.trace_id ? null : t.trace_id)}
                          >
                            {expandedJsonId === t.trace_id ? "Hide JSON" : "Inspect JSON"}
                          </button>
                        </td>
                      </tr>
                      {expandedJsonId === t.trace_id && (
                        <tr>
                          <td colSpan={6}>
                            <pre className="json-pre">{JSON.stringify(t, null, 2)}</pre>
                          </td>
                        </tr>
                      )}
                    </React.Fragment>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        </section>

        <section className="limits-strip" aria-label="Honest demo limits">
          <strong>Honest limits:</strong> {DEMO_MANIFEST.disclaimers.limits}
          <div className="mono" style={{ marginTop: 6, color: "var(--muted)" }}>
            {DEMO_MANIFEST.disclaimers.node}
          </div>
        </section>

        <section className="cta-strip" aria-label="Self-hosting instructions">
          <div className="mono" style={{ fontSize: 13, color: "var(--ink-2)" }}>
            Self-host: docker compose &middot; deploy/k8s/ (HPA, 256Mi limits) &middot; make fault-eval.
          </div>
          <a
            href="https://github.com/Chiranth-D-Nandi/opentelemetry-tail-sampler-rca"
            target="_blank"
            rel="noopener noreferrer"
            className="btn"
          >
            View on GitHub
          </a>
        </section>
      </main>

      <footer>
        <div className="footer-links">
          <span>View my other live projects:</span>
          <a href="https://finance-graph-rag.vercel.app" target="_blank" rel="noopener noreferrer">
            finance-graph-rag.vercel.app
          </a>
          <span>&middot;</span>
          <a href="https://pypi.org/project/llm-supply-sec" target="_blank" rel="noopener noreferrer">
            pypi.org/project/llm-supply-sec
          </a>
          <span>&middot;</span>
          <a href="https://n8n-content-engine.vercel.app" target="_blank" rel="noopener noreferrer">
            n8n-content-engine.vercel.app
          </a>
          <span>&middot;</span>
          <a href="https://chiranth-nandi.vercel.app" target="_blank" rel="noopener noreferrer">
            chiranth-nandi.vercel.app
          </a>
          <span>&middot;</span>
          <a
            href="https://github.com/Chiranth-D-Nandi/opentelemetry-tail-sampler-rca"
            target="_blank"
            rel="noopener noreferrer"
            style={{ display: "inline-flex", alignItems: "center", gap: 4 }}
          >
            <svg width="14" height="14" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
              <path d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27s1.36.09 2 .27c1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.01 8.01 0 0 0 16 8c0-4.42-3.58-8-8-8Z" />
            </svg>
            github.com/Chiranth-D-Nandi/opentelemetry-tail-sampler-rca
          </a>
        </div>
        <div>&copy; 2026 Chiranth D Nandi &middot; Apache-2.0</div>
      </footer>

      {drawerOpen && (
        <div
          className="drawer-backdrop"
          role="dialog"
          aria-modal="true"
          aria-labelledby="drawer-title"
          onClick={(e) => {
            if (e.target === e.currentTarget) setDrawerOpen(false);
          }}
        >
          <div className="drawer-panel">
            <div className="sec-head">
              <h2 id="drawer-title" className="sec-title">Under the hood</h2>
              <button
                ref={drawerCloseBtnRef}
                type="button"
                className="btn"
                onClick={() => setDrawerOpen(false)}
              >
                Close (Esc)
              </button>
            </div>

            <ol style={{ paddingLeft: 18, color: "var(--ink-2)" }}>
              <li><strong>OTLP In:</strong> Pooled gRPC/HTTP receiver decodes into sync.Pool spans (0 allocs/op) with string interning.</li>
              <li><strong>Ring Buffer + Priority Eviction:</strong> Bounded queue drops healthy spans first under overload.</li>
              <li><strong>Sharded Assembly + EWMA/CUSUM:</strong> 64-shard TraceBuffer tracks per-(service, op) quantiles and drift.</li>
              <li><strong>2-Tier Tail Sampling:</strong> 100% fault/tail/GenAI retention + deterministic xxhash baseline budget.</li>
              <li><strong>DAG Critical-Path RCA + ClickHouse OSS:</strong> Exclusive self-time ranks true leaf culprits above upstream victims.</li>
            </ol>

            <h3 className="sec-title" style={{ marginTop: 20, marginBottom: 8 }}>
              Naive OTel Collector Wrapper vs Adaptive Tail Sampler
            </h3>
            <table>
              <thead>
                <tr><th>Dimension</th><th>OTel Wrapper</th><th>Adaptive Tail Sampler</th></tr>
              </thead>
              <tbody>
                <tr><td>Memory</td><td>Unbounded growth</td><td>Bounded + priority eviction</td></tr>
                <tr><td>Thresholds</td><td>Static ms rules</td><td>Adaptive p99 + EWMA/CUSUM</td></tr>
                <tr><td>Attribution</td><td>Upstream blame</td><td>Critical-path self-time leaf RCA</td></tr>
                <tr><td>GenAI Spans</td><td>Opaque HTTP</td><td>Native TTFT / decode / retries</td></tr>
              </tbody>
            </table>

            <div className="mono" style={{ marginTop: 18, fontSize: 12, color: "var(--muted)" }}>
              Repo benchmarks: 116.9K spans/s &middot; p99 7.12 ms &middot; 111/111 Top-1 RCA &middot; 94.4% storage cut.
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
