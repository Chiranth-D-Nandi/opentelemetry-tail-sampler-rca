export interface ScenarioSpec {
  id: string;
  label: string;
  expected_culprit: string;
  anomaly_type: string;
}

export const DEMO_MANIFEST = {
  name: "TracePulse Live Demo",
  background_spans_per_sec: 100,
  max_buffer_mb: 64,
  mesh_label: "api-gateway -> checkout -> payment · inventory -> postgres · ai-advisor (gen_ai)",
  disclaimers: {
    mesh: "Simulated mesh with a real engine, where fault scenarios are scripted via the chaos controller; see OTel Astronomy Shop for real-app testing.",
    node: "Single free-tier node: the 116.9K spans/s, 256MB memory-ceiling, and compression figures are repo-benchmark artifacts rather than this VM.",
    storage: "ClickHouse OSS · single low-memory node · demo",
    limits:
      "Free-tier demo: simulated mesh, real engine, and open-source ClickHouse on one low-memory node (not ClickHouse Cloud, and not sized for scale). Rates are modest and faults are scripted. Multi-replica tail sampling requires consistent trace-ID routing (docs/BENCHMARKS.md). Not an APM product.",
  },
  scenarios: [
    {
      id: "db_latency_spike",
      label: "inventory-db +350ms",
      expected_culprit: "inventory-db",
      anomaly_type: "LATENCY_SPIKE",
    },
    {
      id: "payment_error_burst",
      label: "payment-service 25% 500s",
      expected_culprit: "payment-service",
      anomaly_type: "ERROR_BURST",
    },
    {
      id: "retry_storm",
      label: "checkout -> payment retry storm x5",
      expected_culprit: "payment-service",
      anomaly_type: "RETRY_STORM",
    },
    {
      id: "cascading_timeout",
      label: "upstream timeout cascade",
      expected_culprit: "inventory-db",
      anomaly_type: "CASCADING_TIMEOUT",
    },
    {
      id: "genai_prefill_stall",
      label: "ai-advisor prefill stall (TTFT x4)",
      expected_culprit: "ai-advisor",
      anomaly_type: "GENAI_STALL",
    },
  ] as ScenarioSpec[],
  repo_benchmarks: {
    burst_spans_per_sec: "116.9K",
    ingest_p99_ms: "7.12",
    rca_top1: "111/111",
    storage_reduction_pct: "94.4",
    decode_allocs: "0 allocs/op",
  },
} as const;
