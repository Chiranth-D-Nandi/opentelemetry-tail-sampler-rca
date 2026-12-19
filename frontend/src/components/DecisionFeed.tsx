import React from "react";
import { Incident } from "@/lib/api";

interface DecisionFeedProps {
  incidents: Incident[];
  activeTraceId: string;
  onSelectTrace: (traceId: string) => void;
}

function fmtTime(iso?: string): string {
  if (!iso) return "--:--:--Z";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "--:--:--Z";
  return d.toISOString().slice(11, 19) + "Z";
}

function anomalyChip(type: string): { label: string; tone: "crit" | "warn" | "accent" } {
  switch (type) {
    case "ERROR_BURST":
      return { label: "Kept — error burst", tone: "crit" };
    case "RETRY_STORM":
      return { label: "Kept — retry storm", tone: "warn" };
    case "CASCADING_TIMEOUT":
      return { label: "Kept — timeout cascade", tone: "crit" };
    case "GENAI_STALL":
      return { label: "Kept — GenAI stall", tone: "accent" };
    default:
      return { label: "Kept — latency outlier", tone: "warn" };
  }
}

export function DecisionFeed({ incidents, activeTraceId, onSelectTrace }: DecisionFeedProps) {
  return (
    <div className="panel" aria-live="polite">
      <div className="panel-head">
        <h3 className="panel-title">Decision feed</h3>
        <span className="panel-sub">Newest first, updated every 2s</span>
      </div>

      {incidents.length === 0 ? (
        <p className="empty-line">Waiting for spans. Run a fault to see sampling decisions.</p>
      ) : (
        <div className="feed-list">
          {incidents.slice(0, 5).map((inc) => {
            const sampleTid = inc.sample_trace_ids?.[0] || "";
            const chip = anomalyChip(inc.anomaly_type);
            const active = Boolean(sampleTid && sampleTid === activeTraceId);
            return (
              <button
                key={inc.id}
                type="button"
                className={`feed-row ${active ? "active" : ""}`}
                onClick={() => sampleTid && onSelectTrace(sampleTid)}
              >
                <span style={{ display: "inline-flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
                  <span className="mono" style={{ fontSize: 11, color: "var(--muted)" }}>
                    {fmtTime(inc.last_seen)}
                  </span>
                  <span className={`chip ${chip.tone}`} title={inc.anomaly_type}>
                    {chip.label}
                  </span>
                  <span style={{ fontSize: 13 }}>
                    <strong>{inc.culprit_service}</strong>{" "}
                    <span className="mono" style={{ fontSize: 12, color: "var(--muted)" }}>
                      {inc.culprit_operation}
                    </span>
                  </span>
                </span>
                <span className="mono" style={{ fontSize: 12, color: "var(--muted)" }}>
                  +{inc.self_time_delta_ms.toFixed(1)} ms
                </span>
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}
