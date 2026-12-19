import React from "react";

interface InlineAlertProps {
  message: string;
  tone?: "crit" | "warn";
  onRetry?: () => void;
  retryLabel?: string;
  onDismiss?: () => void;
}

export function InlineAlert({
  message,
  tone = "crit",
  onRetry,
  retryLabel = "Try again",
  onDismiss,
}: InlineAlertProps) {
  return (
    <div
      className={`inline-alert ${tone === "warn" ? "warn" : ""}`}
      role="alert"
      aria-live="assertive"
    >
      <span>{message}</span>
      <div className="alert-actions">
        {onRetry && (
          <button type="button" className="btn btn-sm" onClick={onRetry}>
            {retryLabel}
          </button>
        )}
        {onDismiss && (
          <button type="button" className="btn btn-sm btn-ghost" onClick={onDismiss}>
            Dismiss
          </button>
        )}
      </div>
    </div>
  );
}
