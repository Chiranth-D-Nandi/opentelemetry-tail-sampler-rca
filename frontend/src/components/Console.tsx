"use client";

import React, { useCallback, useEffect, useState } from "react";
import {
  fetchIncidents,
  fetchStats,
  fetchTraceById,
  Incident,
  postChaos,
  postFlood,
  postReset,
  SamplingStatsResponse,
  SpanRecord,
} from "@/lib/api";
import { FAULT_SCENARIOS } from "@/lib/manifest";
import { DecisionFeed } from "./DecisionFeed";
import { InlineAlert } from "./InlineAlert";
import { RootCause } from "./RootCause";
import { EngineStatus, StatusPill } from "./StatusPill";
import { Waterfall } from "./Waterfall";

export function Console() {
  const [scenario, setScenario] = useState(FAULT_SCENARIOS[0].id);
  const [status, setStatus] = useState<EngineStatus>("connecting");
  const [stats, setStats] = useState<SamplingStatsResponse | null>(null);
  const [incidents, setIncidents] = useState<Incident[]>([]);
  const [activeTraceId, setActiveTraceId] = useState("");
  const [spans, setSpans] = useState<SpanRecord[]>([]);
  const [lastReset, setLastReset] = useState<string>("never");

  const [busy, setBusy] = useState(false);
  const [actionAlert, setActionAlert] = useState<{
    message: string;
    tone: "crit" | "warn";
    retry?: () => void;
  } | null>(null);
  const [floodSummary, setFloodSummary] = useState<string | null>(null);

  const loadTrace = useCallback(async (tid: string) => {
    setActiveTraceId(tid);
    try {
      const data = await fetchTraceById(tid);
      setSpans(data);
    } catch {
      setSpans([]);
    }
  }, []);

  const poll = useCallback(async (signal?: AbortSignal) => {
    try {
      const [s, inc] = await Promise.all([fetchStats(signal), fetchIncidents(signal)]);
      setStats(s);
      setIncidents(inc);
      setStatus("live");
      setActiveTraceId((prev) => {
        if (prev) return prev;
        const first = inc[0]?.sample_trace_ids?.[0];
        if (first) {
          void fetchTraceById(first, signal).then(setSpans).catch(() => {});
          return first;
        }
        return prev;
      });
    } catch (err) {
      if ((err as Error).name === "AbortError") return;
      setStatus("offline");
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    const initial = setTimeout(() => void poll(controller.signal), 0);
    const id = setInterval(() => void poll(controller.signal), 2000);
    return () => {
      controller.abort();
      clearTimeout(initial);
      clearInterval(id);
    };
  }, [poll]);

  const handleRunFault = async () => {
    setBusy(true);
    setActionAlert(null);
    setFloodSummary(null);
    try {
      const res = await postChaos(scenario);
      if (res.status === 403) {
        setActionAlert({
          message: "Fault injection is disabled while read-only mode is active.",
          tone: "warn",
        });
      } else if (res.status === 429) {
        setActionAlert({
          message: "Fault injection rate limit reached. Try again later.",
          tone: "warn",
        });
      } else if (res.status >= 400) {
        setActionAlert({
          message: `Fault injection failed: ${res.message || `HTTP ${res.status}`}.`,
          tone: "crit",
          retry: () => void handleRunFault(),
        });
      } else {
        setActiveTraceId("");
        setSpans([]);
        void poll();
      }
    } catch (err) {
      setActionAlert({
        message: `Fault injection failed: ${(err as Error).message}.`,
        tone: "crit",
        retry: () => void handleRunFault(),
      });
    } finally {
      setBusy(false);
    }
  };

  const handleFlood = async () => {
    setBusy(true);
    setActionAlert(null);
    try {
      const res = await postFlood();
      if (res.status === 403) {
        setActionAlert({
          message: "Overload test is disabled while read-only mode is active.",
          tone: "warn",
        });
      } else if (res.status >= 400) {
        setActionAlert({
          message: `Overload test failed: ${res.message || `HTTP ${res.status}`}.`,
          tone: "crit",
          retry: () => void handleFlood(),
        });
      } else {
        setFloodSummary(
          "Offered 10x background traffic for 5s so healthy spans are shed before errors and anomalies while the buffer stays within its watermark."
        );
        void poll();
      }
    } catch (err) {
      setActionAlert({
        message: `Overload test failed: ${(err as Error).message}.`,
        tone: "crit",
        retry: () => void handleFlood(),
      });
    } finally {
      setBusy(false);
    }
  };

  const handleReset = async () => {
    setBusy(true);
    setActionAlert(null);
    setFloodSummary(null);
    try {
      const res = await postReset();
      if (res.status >= 400) {
        setActionAlert({
          message: `Reset failed: ${res.message || `HTTP ${res.status}`}.`,
          tone: "crit",
          retry: () => void handleReset(),
        });
      } else {
        setActiveTraceId("");
        setSpans([]);
        setIncidents([]);
        setLastReset(new Date().toISOString().slice(11, 19) + "Z");
        void poll();
      }
    } catch (err) {
      setActionAlert({
        message: `Reset failed: ${(err as Error).message}.`,
        tone: "crit",
        retry: () => void handleReset(),
      });
    } finally {
      setBusy(false);
    }
  };

  const offline = status === "offline";

  return (
    <div id="console" className="card console-card">
      <div className="console-head">
        <h2 className="panel-title">Live fault injection</h2>
        <div className="status-inline">
          <StatusPill status={status} />
          {offline && <span className="mono status-sub">engine unreachable</span>}
          <span className="mono status-sub">reset: {lastReset}</span>
        </div>
      </div>

      <div className="console-controls-row">
        <label htmlFor="failure-mode" className="sr-only">
          Failure mode
        </label>
        <select
          id="failure-mode"
          className="select-control"
          value={scenario}
          onChange={(e) => setScenario(e.target.value)}
          disabled={busy}
        >
          {FAULT_SCENARIOS.map((s) => (
            <option key={s.id} value={s.id}>
              {s.label} ({s.id})
            </option>
          ))}
        </select>

        <button
          type="button"
          className="btn btn-primary"
          disabled={busy || offline}
          onClick={handleRunFault}
        >
          Run fault
        </button>
        <button
          type="button"
          className="btn"
          disabled={busy || offline}
          onClick={handleFlood}
        >
          Overload test, 5s
        </button>
        <button
          type="button"
          className="btn btn-ghost"
          disabled={busy}
          onClick={handleReset}
        >
          Reset run
        </button>
      </div>

      {offline && (
        <InlineAlert
          message="Live engine unreachable."
          tone="warn"
          retryLabel="Retry"
          onRetry={() => void poll()}
        />
      )}

      {actionAlert && (
        <InlineAlert
          message={actionAlert.message}
          tone={actionAlert.tone}
          onRetry={actionAlert.retry}
          onDismiss={() => setActionAlert(null)}
        />
      )}

      {floodSummary && (
        <p className="footnote" style={{ color: "var(--ink)", marginTop: 10 }}>
          {floodSummary}
          {stats?.ingest?.shed_spans !== undefined && (
            <span className="mono" style={{ marginLeft: 8, color: "var(--muted)" }}>
              shed: {stats.ingest.shed_spans.toLocaleString()}
            </span>
          )}
        </p>
      )}

      <div className="console-panels">
        <div className="sub-panel" style={{ minHeight: 0 }}>
          <div className="panel-head">
            <h3 className="panel-title">Live container vs repo benchmark</h3>
            <span className="panel-sub">Observed runtime counters alongside AMD Ryzen 7 7840HS artifact</span>
          </div>
          <div style={{ overflowX: "auto" }}>
            <table className="tradeoff-table">
              <thead>
                <tr style={{ fontSize: 11, color: "var(--muted)", textAlign: "left" }}>
                  <th style={{ padding: "4px 6px" }}>Metric</th>
                  <th style={{ padding: "4px 6px" }}>Live backend</th>
                  <th style={{ padding: "4px 6px" }}>Repo benchmark</th>
                </tr>
              </thead>
              <tbody className="mono" style={{ fontSize: 12 }}>
                <tr>
                  <td>Ingested / Shed spans</td>
                  <td>
                    {stats?.ingest?.ingested_spans?.toLocaleString() ?? "--"} /{" "}
                    {stats?.ingest?.shed_spans?.toLocaleString() ?? "--"}
                  </td>
                  <td>468,000 / 0 (4s burst)</td>
                </tr>
                <tr>
                  <td>Go Heap / Sys / GCs</td>
                  <td>
                    {stats?.runtime
                      ? `${stats.runtime.heap_alloc_mb?.toFixed(1)} MB / ${stats.runtime.sys_mb?.toFixed(1)} MB / ${stats.runtime.num_gc}`
                      : "--"}
                  </td>
                  <td>69.2 MB / 110.2 MB / 38</td>
                </tr>
                <tr>
                  <td>Buffer used / watermark</td>
                  <td>
                    {stats?.buffer
                      ? `${((stats.buffer.bytes ?? 0) / (1024 * 1024)).toFixed(2)} MB / 64 MB (${stats.buffer.active_traces ?? 0} traces)`
                      : "--"}
                  </td>
                  <td>128 MB watermark</td>
                </tr>
                <tr>
                  <td>Storage engine / ratio</td>
                  <td>
                    {stats?.storage
                      ? `${stats.storage.backend} (${(stats.storage.compression_ratio ?? 1).toFixed(2)}x)`
                      : "--"}
                  </td>
                  <td>ClickHouse MergeTree (ZSTD(3))</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
        <DecisionFeed
          incidents={incidents}
          activeTraceId={activeTraceId}
          onSelectTrace={loadTrace}
        />
        <RootCause spans={spans} />
        <Waterfall spans={spans} traceId={activeTraceId} stats={stats} />
      </div>
    </div>
  );
}
