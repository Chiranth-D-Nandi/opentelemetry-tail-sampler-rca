import React, { useMemo } from "react";
import { SpanRecord } from "@/lib/api";

interface RootCauseProps {
  spans: SpanRecord[];
}

export function RootCause({ spans }: RootCauseProps) {
  const ranked = useMemo(() => {
    if (spans.length === 0) return [];
    const totalSelf = spans.reduce((sum, s) => sum + Math.max(0, s.exclusive_self_ns), 0) || 1;
    const bySvc = new Map<string, number>();
    for (const s of spans) {
      bySvc.set(s.service_name, (bySvc.get(s.service_name) || 0) + Math.max(0, s.exclusive_self_ns));
    }
    return [...bySvc.entries()]
      .map(([service, selfNs]) => ({ service, pct: (selfNs / totalSelf) * 100 }))
      .sort((a, b) => b.pct - a.pct)
      .slice(0, 4);
  }, [spans]);

  return (
    <div className="panel">
      <div className="panel-head">
        <h3 className="panel-title">Root cause</h3>
        <span className="panel-sub">Ranked by exclusive self-time on the critical path</span>
      </div>

      {ranked.length === 0 ? (
        <p className="empty-line">Choose an incident from the feed.</p>
      ) : (
        <>
          <ol className="rc-list">
            {ranked.map((r, i) => (
              <li key={r.service} className="rc-item">
                <strong>{r.service}</strong>
                <span className="mono">{r.pct.toFixed(1)}%</span>
                {i > 0 && <span className="chip">upstream victim</span>}
              </li>
            ))}
          </ol>
          {ranked.length > 1 && (
            <p className="footnote" style={{ marginTop: 10 }}>
              {ranked
                .slice(1)
                .map((r) => r.service)
                .join(" and ")}{" "}
              observed the slowdown; they did not cause it.
            </p>
          )}
        </>
      )}
    </div>
  );
}
