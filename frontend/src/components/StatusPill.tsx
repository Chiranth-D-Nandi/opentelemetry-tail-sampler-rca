import React from "react";

export type EngineStatus = "live" | "connecting" | "offline";

export function StatusPill({ status }: { status: EngineStatus }) {
  const label =
    status === "live" ? "live" : status === "connecting" ? "connecting" : "offline";
  return (
    <span className="status-pill" role="status" aria-live="polite">
      <span className={`status-dot ${status}`} aria-hidden="true" />
      <span>{label}</span>
    </span>
  );
}
