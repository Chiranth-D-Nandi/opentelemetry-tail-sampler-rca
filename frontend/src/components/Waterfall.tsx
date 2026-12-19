import React, { useMemo, useState } from "react";
import { SamplingStatsResponse, SpanRecord } from "@/lib/api";

interface WaterfallProps {
  spans: SpanRecord[];
  traceId: string;
  stats: SamplingStatsResponse | null;
}

export function Waterfall({ spans, traceId, stats }: WaterfallProps) {
  const [expandedSpanId, setExpandedSpanId] = useState<string | null>(null);

  const bounds = useMemo(() => {
    if (spans.length === 0) return { min: 0, total: 1 };
    const min = Math.min(...spans.map((s) => s.start_time_ns));
    const max = Math.max(...spans.map((s) => s.end_time_ns));
    return { min, total: Math.max(1, max - min) };
  }, [spans]);

  const kept = stats?.sampling?.total_spans_retained;
  const evaluated = stats?.sampling?.total_spans_evaluated;
  const saved = stats?.sampling?.storage_savings_pct;
  const dropped =
    evaluated !== undefined && kept !== undefined ? Math.max(0, evaluated - kept) : undefined;

  return (
    <div className="panel">
      <div className="panel-head">
        <h3 className="panel-title">Critical path</h3>
        {traceId && (
          <span className="mono" style={{ fontSize: 11, color: "var(--muted)" }}>
            {traceId}
          </span>
        )}
      </div>

      {spans.length === 0 ? (
        <div className="wf-empty">Select an incident above to inspect its critical path.</div>
      ) : (
        <div>
          {spans.map((sp) => {
            const left = ((sp.start_time_ns - bounds.min) / bounds.total) * 100;
            const width = Math.max(1, (sp.duration_ns / bounds.total) * 100);
            const isErr = sp.status_code === 2 || (sp.http_status_code ?? 0) >= 500;
            const isOpen = expandedSpanId === sp.span_id;
            return (
              <div key={sp.span_id} className="wf-row-wrap">
                <div className="wf-row">
                  <div className="wf-name" title={`${sp.service_name} ${sp.operation_name}`}>
                    <strong>{sp.service_name}</strong>{" "}
                    <span className="mono" style={{ color: "var(--muted)" }}>
                      {sp.operation_name}
                    </span>
                  </div>
                  <div className="wf-track">
                    <div
                      className={`wf-bar ${isErr ? "err" : sp.on_critical_path ? "cp" : ""}`}
                      style={{ left: `${left}%`, width: `${width}%` }}
                    />
                  </div>
                  <div className="mono">
                    {isErr && <span style={{ color: "var(--crit)", marginRight: 4 }}>!</span>}
                    {(sp.duration_ns / 1e6).toFixed(1)} ms
                  </div>
                  <button
                    type="button"
                    className="btn btn-sm btn-ghost wf-inspect"
                    onClick={() => setExpandedSpanId(isOpen ? null : sp.span_id)}
                  >
                    {isOpen ? "Hide" : "Inspect"}
                  </button>
                </div>
                {isOpen && <pre className="json-box">{JSON.stringify(sp, null, 2)}</pre>}
              </div>
            );
          })}
        </div>
      )}

      {kept !== undefined && evaluated !== undefined && (
        <div className="sampling-row">
          <span>
            kept {kept.toLocaleString()} / evaluated {evaluated.toLocaleString()}
          </span>
          {saved !== undefined && <span>storage avoided {saved.toFixed(1)}%</span>}
          {dropped !== undefined && <span>baseline dropped {dropped.toLocaleString()}</span>}
        </div>
      )}
    </div>
  );
}
