export const API_BASE =
  process.env.NEXT_PUBLIC_API_BASE_URL ||
  (process.env.NODE_ENV === "development" ? "http://localhost:8080" : "");

export interface SamplingStatsResponse {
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

export interface Incident {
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
  last_seen?: string;
}

export interface TraceSummary {
  trace_id: string;
  root_service: string;
  root_operation: string;
  duration_ms: number;
  span_count: number;
  error_count: number;
  sampling_decision: string;
  gen_ai_model?: string;
  start_time_ns?: number;
}

export interface SpanRecord {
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

function requireBase(): string {
  if (!API_BASE) {
    throw new Error("API base URL is not configured (NEXT_PUBLIC_API_BASE_URL).");
  }
  return API_BASE;
}

export async function fetchStats(signal?: AbortSignal): Promise<SamplingStatsResponse> {
  const r = await fetch(`${requireBase()}/api/v1/stats/sampling`, { signal });
  if (!r.ok) throw new Error(`Stats request failed (${r.status})`);
  return r.json();
}

export async function fetchIncidents(signal?: AbortSignal): Promise<Incident[]> {
  const r = await fetch(`${requireBase()}/api/v1/incidents`, { signal });
  if (!r.ok) throw new Error(`Incidents request failed (${r.status})`);
  const d = await r.json();
  return d.incidents || [];
}

export async function fetchTraces(
  opts: { service?: string; decision?: string; limit?: number } = {},
  signal?: AbortSignal
): Promise<TraceSummary[]> {
  const svc = encodeURIComponent(opts.service?.trim() || "");
  const dec = encodeURIComponent(opts.decision?.trim() || "");
  const limit = opts.limit ?? 20;
  const r = await fetch(
    `${requireBase()}/api/v1/traces?service=${svc}&sampling_decision=${dec}&limit=${limit}`,
    { signal }
  );
  if (!r.ok) throw new Error(`Traces request failed (${r.status})`);
  const d = await r.json();
  return d.traces || [];
}

export async function fetchTraceById(traceId: string, signal?: AbortSignal): Promise<SpanRecord[]> {
  const r = await fetch(`${requireBase()}/api/v1/traces/${encodeURIComponent(traceId)}`, {
    signal,
  });
  if (!r.ok) throw new Error(`Trace lookup failed (${r.status})`);
  const d = await r.json();
  return d.spans || [];
}

export async function postChaos(scenario: string): Promise<{ status: number; message?: string }> {
  const r = await fetch(`${requireBase()}/demo/chaos`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ scenario }),
  });
  let msg: string | undefined;
  try {
    const body = await r.json();
    msg = body.error || body.status;
  } catch {
    msg = undefined;
  }
  return { status: r.status, message: msg };
}

export async function postFlood(): Promise<{ status: number; message?: string }> {
  const r = await fetch(`${requireBase()}/demo/flood`, { method: "POST" });
  let msg: string | undefined;
  try {
    const body = await r.json();
    msg = body.error || body.status;
  } catch {
    msg = undefined;
  }
  return { status: r.status, message: msg };
}

export async function postReset(): Promise<{ status: number; message?: string }> {
  const r = await fetch(`${requireBase()}/demo/reset`, { method: "POST" });
  let msg: string | undefined;
  try {
    const body = await r.json();
    msg = body.error || body.status;
  } catch {
    msg = undefined;
  }
  return { status: r.status, message: msg };
}
