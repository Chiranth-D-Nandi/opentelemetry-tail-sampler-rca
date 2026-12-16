// Exact committed artifact from benchmarks/results/fault_eval_results.json
// Used strictly for the client-side "replayed artifact" Head-vs-Tail comparison toggle.
export interface ReplayedScenario {
  scenario: string;
  expected_culprit: string;
  predicted_top1_culprit: string;
  anomaly_type: string;
  faulty_traces_injected: number;
  faulty_traces_retained: number;
  fault_recall_pct: number;
  head_5pct_recall_pct: number;
}

export const FAULT_EVAL_ARTIFACT = {
  overall_top1_precision_pct: 100,
  overall_fault_recall_pct: 100,
  head_5pct_recall_pct: 3.6,
  total_spans_evaluated: 3230,
  total_spans_retained: 225,
  storage_savings_pct: 93.03,
  scenarios: [
    {
      scenario: "db_latency_spike",
      expected_culprit: "inventory-db",
      predicted_top1_culprit: "inventory-db",
      anomaly_type: "LATENCY_SPIKE",
      faulty_traces_injected: 25,
      faulty_traces_retained: 25,
      fault_recall_pct: 100,
      head_5pct_recall_pct: 0,
    },
    {
      scenario: "payment_error_burst",
      expected_culprit: "payment-service",
      predicted_top1_culprit: "payment-service",
      anomaly_type: "ERROR_BURST",
      faulty_traces_injected: 11,
      faulty_traces_retained: 11,
      fault_recall_pct: 100,
      head_5pct_recall_pct: 0,
    },
    {
      scenario: "retry_storm",
      expected_culprit: "payment-service",
      predicted_top1_culprit: "payment-service",
      anomaly_type: "RETRY_STORM",
      faulty_traces_injected: 25,
      faulty_traces_retained: 25,
      fault_recall_pct: 100,
      head_5pct_recall_pct: 4,
    },
    {
      scenario: "cascading_timeout",
      expected_culprit: "inventory-db",
      predicted_top1_culprit: "inventory-db",
      anomaly_type: "ERROR_BURST",
      faulty_traces_injected: 25,
      faulty_traces_retained: 25,
      fault_recall_pct: 100,
      head_5pct_recall_pct: 4,
    },
    {
      scenario: "genai_prefill_stall",
      expected_culprit: "ai-advisor",
      predicted_top1_culprit: "ai-advisor",
      anomaly_type: "GENAI_STALL",
      faulty_traces_injected: 25,
      faulty_traces_retained: 25,
      fault_recall_pct: 100,
      head_5pct_recall_pct: 8,
    },
  ] as ReplayedScenario[],
};
