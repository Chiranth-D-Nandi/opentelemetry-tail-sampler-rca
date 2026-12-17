package api

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/tracepulse/tracepulse/internal/demo"
	"github.com/tracepulse/tracepulse/internal/ingest"
	"github.com/tracepulse/tracepulse/internal/rca"
	"github.com/tracepulse/tracepulse/internal/sampler"
	"github.com/tracepulse/tracepulse/internal/storage"
	"github.com/tracepulse/tracepulse/testbed"
	"github.com/tracepulse/tracepulse/web"
)

// Server serves the TracePulse HTTP/JSON Query API, Prometheus /metrics,
// health probes, and the embedded live Web Explorer.
type Server struct {
	store    storage.Store
	ring     *ingest.RingBuffer
	buf      *sampler.TraceBuffer
	sampler  *sampler.Sampler
	rcaAgg   *rca.IncidentAggregator
	demoCtrl *demo.Controller
	mux      *http.ServeMux
}

// NewServer constructs the HTTP API router.
func NewServer(
	store storage.Store,
	ring *ingest.RingBuffer,
	buf *sampler.TraceBuffer,
	smp *sampler.Sampler,
	rcaAgg *rca.IncidentAggregator,
	reg prometheus.Gatherer,
) *Server {
	s := &Server{
		store:   store,
		ring:    ring,
		buf:     buf,
		sampler: smp,
		rcaAgg:  rcaAgg,
		mux:     http.NewServeMux(),
	}
	if reg == nil {
		reg = prometheus.DefaultGatherer
	}

	s.mux.HandleFunc("/healthz", s.handleHealth)
	s.mux.HandleFunc("/readyz", s.handleReady)
	s.mux.Handle("/metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))

	s.mux.HandleFunc("/api/v1/traces", s.handleTraces)
	s.mux.HandleFunc("/api/v1/traces/", s.handleTraceByID)
	s.mux.HandleFunc("/api/v1/topology", s.handleTopology)
	s.mux.HandleFunc("/api/v1/incidents", s.handleIncidents)
	s.mux.HandleFunc("/api/v1/stats/sampling", s.handleSamplingStats)

	s.mux.HandleFunc("/demo/chaos", s.handleDemoChaos)
	s.mux.HandleFunc("/demo/flood", s.handleDemoFlood)
	s.mux.HandleFunc("/demo/reset", s.handleDemoReset)

	sub, _ := fs.Sub(web.Assets, ".")
	s.mux.Handle("/", http.FileServer(http.FS(sub)))
	return s
}

// SetDemoController enables DEMO_MODE endpoints and CORS on the HTTP server.
func (s *Server) SetDemoController(ctrl *demo.Controller) {
	s.demoCtrl = ctrl
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.demoCtrl != nil {
		origin := os.Getenv("DEMO_CORS_ORIGIN")
		if origin == "" {
			origin = "*"
		}
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Demo-Reset-Token")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	if s.demoCtrl != nil {
		storageLabel := "memory"
		if _, ok := s.store.(*storage.ClickHouseStore); ok {
			storageLabel = "clickhouse-oss"
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":                    "ok",
			"mode":                      "demo",
			"mesh":                      "simulated",
			"storage":                   storageLabel,
			"spans_background_per_sec":  s.demoCtrl.BackgroundSpansPerSec(),
			"active_scenario":           s.demoCtrl.Scenario(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "not_ready", "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleDemoChaos(w http.ResponseWriter, r *http.Request) {
	if s.demoCtrl == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	if s.demoCtrl.ReadOnly() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "demo is in read-only mode (DEMO_READONLY=true)"})
		return
	}
	if !s.demoCtrl.ChaosLimiter().Allow(demo.ClientIP(r)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate limit exceeded (10/hr/IP)"})
		return
	}
	var req struct {
		Scenario string `json:"scenario"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Scenario == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid scenario"})
		return
	}
	sc := testbed.FaultScenario(req.Scenario)
	switch sc {
	case testbed.ScenarioHealthy, testbed.ScenarioDBLatencySpike, testbed.ScenarioPaymentError,
		testbed.ScenarioRetryStorm, testbed.ScenarioCascadingTimeout, testbed.ScenarioGenAIPrefill:
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown scenario: " + req.Scenario})
		return
	}
	s.demoCtrl.SetScenario(sc)
	writeJSON(w, http.StatusOK, map[string]any{"status": "injected", "scenario": sc})
}

func (s *Server) handleDemoFlood(w http.ResponseWriter, r *http.Request) {
	if s.demoCtrl == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	if s.demoCtrl.ReadOnly() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "demo is in read-only mode (DEMO_READONLY=true)"})
		return
	}
	if !s.demoCtrl.FloodLimiter().Allow(demo.ClientIP(r)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate limit exceeded (10/hr/IP)"})
		return
	}
	started := s.demoCtrl.TriggerFlood()
	writeJSON(w, http.StatusOK, map[string]any{"status": "flooding", "started": started})
}

func (s *Server) handleDemoReset(w http.ResponseWriter, r *http.Request) {
	if s.demoCtrl == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	if !s.demoCtrl.ValidResetToken(r) && !s.demoCtrl.ResetLimiter().Allow(demo.ClientIP(r)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate limit exceeded (10/hr/IP)"})
		return
	}
	s.demoCtrl.SetScenario(testbed.ScenarioHealthy)
	s.ring.Reset()
	s.buf.Reset()
	s.sampler.Reset()
	s.rcaAgg.Reset()
	if err := s.store.Reset(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "reset"})
}

func (s *Server) handleTraces(w http.ResponseWriter, r *http.Request) {
	q := storage.TraceQuery{
		Service:          r.URL.Query().Get("service"),
		Operation:        r.URL.Query().Get("operation"),
		Status:           r.URL.Query().Get("status"),
		SamplingDecision: r.URL.Query().Get("sampling_decision"),
		GenAIModel:       r.URL.Query().Get("gen_ai_model"),
	}
	if v := r.URL.Query().Get("min_duration_ms"); v != "" {
		q.MinDurationMs, _ = strconv.ParseFloat(v, 64)
	}
	if v := r.URL.Query().Get("limit"); v != "" {
		q.Limit, _ = strconv.Atoi(v)
	}
	if v := r.URL.Query().Get("since"); v != "" {
		q.Since, _ = time.ParseDuration(v)
	}

	traces, err := s.store.QueryTraces(r.Context(), q)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"traces": traces})
}

func (s *Server) handleTraceByID(w http.ResponseWriter, r *http.Request) {
	tid := strings.TrimPrefix(r.URL.Path, "/api/v1/traces/")
	if tid == "" {
		http.NotFound(w, r)
		return
	}
	spans, err := s.store.GetTrace(r.Context(), tid)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if len(spans) == 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "trace not found"})
		return
	}

	var cpIDs []string
	for _, sp := range spans {
		if sp.OnCriticalPath {
			cpIDs = append(cpIDs, sp.SpanID)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"trace_id":               tid,
		"spans":                  spans,
		"critical_path_span_ids": cpIDs,
	})
}

func (s *Server) handleTopology(w http.ResponseWriter, r *http.Request) {
	edges, err := s.store.GetTopology(r.Context(), 15*time.Minute)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"edges": edges})
}

func (s *Server) handleIncidents(w http.ResponseWriter, _ *http.Request) {
	incidents := s.rcaAgg.ActiveIncidents(time.Now())
	writeJSON(w, http.StatusOK, map[string]any{"incidents": incidents})
}

func (s *Server) handleSamplingStats(w http.ResponseWriter, r *http.Request) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	ingested, shed := s.ring.Stats()
	bufBytes, bufTraces, bufEvicted := s.buf.Stats()
	comp, _ := s.store.GetCompressionStats(r.Context())

	writeJSON(w, http.StatusOK, map[string]any{
		"ingest": map[string]any{
			"ingested_spans": ingested,
			"shed_spans":     shed,
			"fill_ratio":     s.ring.FillRatio(),
		},
		"buffer": map[string]any{
			"bytes":          bufBytes,
			"active_traces":  bufTraces,
			"evicted_traces": bufEvicted,
		},
		"sampling": s.sampler.Stats(),
		"storage":  comp,
		"runtime": map[string]any{
			"heap_alloc_mb": float64(ms.HeapAlloc) / (1024 * 1024),
			"heap_inuse_mb": float64(ms.HeapInuse) / (1024 * 1024),
			"sys_mb":        float64(ms.Sys) / (1024 * 1024),
			"num_gc":        ms.NumGC,
			"pause_total_ms": float64(ms.PauseTotalNs) / 1e6,
		},
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
