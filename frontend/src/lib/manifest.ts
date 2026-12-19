export interface ScenarioSpec {
  id: string;
  label: string;
  expected_culprit: string;
  anomaly_type: string;
}

export const FAULT_SCENARIOS: ScenarioSpec[] = [
  {
    id: "db_latency_spike",
    label: "Database slowdown",
    expected_culprit: "inventory-db",
    anomaly_type: "LATENCY_SPIKE",
  },
  {
    id: "payment_error_burst",
    label: "Payment error burst",
    expected_culprit: "payment-service",
    anomaly_type: "ERROR_BURST",
  },
  {
    id: "retry_storm",
    label: "Retry storm",
    expected_culprit: "payment-service",
    anomaly_type: "RETRY_STORM",
  },
  {
    id: "cascading_timeout",
    label: "Cascading timeout",
    expected_culprit: "inventory-db",
    anomaly_type: "CASCADING_TIMEOUT",
  },
  {
    id: "genai_prefill_stall",
    label: "AI advisor prefill stall",
    expected_culprit: "ai-advisor",
    anomaly_type: "GENAI_STALL",
  },
];

export const VERDICT_META: Record<string, { label: string; gate: string; tone: "accent" | "crit" | "warn" | "neutral" }> = {
  RETAIN_ERROR: {
    label: "Kept — error status",
    gate: "Error status or HTTP 5xx",
    tone: "crit",
  },
  RETAIN_LATENCY_TAIL: {
    label: "Kept — latency outlier",
    gate: "> 1.5x dynamic p99 baseline",
    tone: "warn",
  },
  RETAIN_CUSUM_DRIFT: {
    label: "Kept — CUSUM drift",
    gate: "One-sided CUSUM alarm active",
    tone: "warn",
  },
  RETAIN_STRUCTURAL_ANOMALY: {
    label: "Kept — structural anomaly",
    gate: "Span count > 3x baseline or retry loop",
    tone: "warn",
  },
  RETAIN_GENAI_ANOMALY: {
    label: "Kept — GenAI anomaly",
    gate: "TTFT prefill stall or tool retry loop",
    tone: "accent",
  },
  SAMPLE_BASELINE: {
    label: "Kept — baseline sample",
    gate: "Tier-2 deterministic xxhash budget",
    tone: "neutral",
  },
  DROP_BASELINE: {
    label: "Dropped — healthy baseline",
    gate: "Outside Tier-2 sampling budget",
    tone: "neutral",
  },
};
