package testbed

import (
	"context"
	"fmt"
	"math/rand"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"
)

// FaultScenario names one of the 5 scripted fault-injection scenarios.
type FaultScenario string

const (
	ScenarioHealthy          FaultScenario = "healthy"
	ScenarioDBLatencySpike   FaultScenario = "db_latency_spike"
	ScenarioPaymentError     FaultScenario = "payment_error_burst"
	ScenarioRetryStorm       FaultScenario = "retry_storm"
	ScenarioCascadingTimeout FaultScenario = "cascading_timeout"
	ScenarioGenAIPrefill     FaultScenario = "genai_prefill_stall"
)

// Mesh simulates an 8-service + AI-Advisor microservice architecture using real
// OpenTelemetry Go SDK TracerProviders exporting OTLP/gRPC spans to TracePulse.
type Mesh struct {
	providers map[string]*sdktrace.TracerProvider
	tracers   map[string]trace.Tracer

	mu       sync.RWMutex
	scenario FaultScenario
}

// NewMesh initializes real OTel TracerProviders for all 8 services + vector-db.
func NewMesh(ctx context.Context, otlpEndpoint string) (*Mesh, error) {
	services := []string{
		"api-gateway",
		"auth-service",
		"checkout-service",
		"cart-service",
		"payment-service",
		"inventory-service",
		"inventory-db",
		"ai-advisor",
		"vector-db",
	}

	m := &Mesh{
		providers: make(map[string]*sdktrace.TracerProvider, len(services)),
		tracers:   make(map[string]trace.Tracer, len(services)),
		scenario:  ScenarioHealthy,
	}

	for _, svc := range services {
		exp, err := otlptracegrpc.New(ctx,
			otlptracegrpc.WithEndpoint(otlpEndpoint),
			otlptracegrpc.WithInsecure(),
		)
		if err != nil {
			return nil, fmt.Errorf("create otlp exporter for %s: %w", svc, err)
		}
		res, _ := resource.Merge(
			resource.Default(),
			resource.NewWithAttributes(
				semconv.SchemaURL,
				semconv.ServiceName(svc),
			),
		)
		tp := sdktrace.NewTracerProvider(
			sdktrace.WithBatcher(exp,
				sdktrace.WithBatchTimeout(100*time.Millisecond),
				sdktrace.WithMaxExportBatchSize(512),
			),
			sdktrace.WithResource(res),
		)
		m.providers[svc] = tp
		m.tracers[svc] = tp.Tracer("tracepulse-testbed")
	}
	return m, nil
}

// SetScenario switches the active fault-injection scenario.
func (m *Mesh) SetScenario(s FaultScenario) {
	m.mu.Lock()
	m.scenario = s
	m.mu.Unlock()
}

// Scenario returns the active fault-injection scenario.
func (m *Mesh) Scenario() FaultScenario {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.scenario
}

// EmitTrace simulates one end-to-end request through the microservice mesh
// using realistic timestamps (simulated fast without sleeping real wall-clock
// hundreds of milliseconds when fastSim=true, or with real delays if fastSim=false).
// Returns true if the trace had an injected fault.
func (m *Mesh) EmitTrace(ctx context.Context, rng *rand.Rand, includeAI bool) (traceID string, isFaulty bool) {
	sc := m.Scenario()
	base := time.Now().Add(-500 * time.Millisecond)
	t := base

	if includeAI {
		return m.emitAITrace(ctx, rng, sc, t)
	}
	return m.emitCheckoutTrace(ctx, rng, sc, t)
}

func (m *Mesh) emitCheckoutTrace(ctx context.Context, rng *rand.Rand, sc FaultScenario, t0 time.Time) (string, bool) {
	var isFaulty bool

	// Compute simulated durations (ns).
	authDur := time.Duration(4+rng.Intn(4)) * time.Millisecond
	cartDur := time.Duration(6+rng.Intn(5)) * time.Millisecond
	payDur := time.Duration(12+rng.Intn(8)) * time.Millisecond
	invSvcDur := time.Duration(5+rng.Intn(4)) * time.Millisecond
	dbDur := time.Duration(8+rng.Intn(6)) * time.Millisecond

	payErr := false
	timeoutErr := false
	retries := 1

	switch sc {
	case ScenarioDBLatencySpike:
		dbDur += 360 * time.Millisecond
		isFaulty = true
	case ScenarioPaymentError:
		if rng.Float64() < 0.35 {
			payErr = true
			isFaulty = true
		}
	case ScenarioRetryStorm:
		retries = 5
		isFaulty = true
	case ScenarioCascadingTimeout:
		dbDur += 550 * time.Millisecond
		timeoutErr = true
		isFaulty = true
	}

	// Sequential timeline simulation:
	// api-gateway -> auth-service, then checkout-service -> (cart-service || inventory-service -> inventory-db), then payment-service.
	authEnd := t0.Add(2*time.Millisecond + authDur)
	coStart := authEnd.Add(1 * time.Millisecond)

	cartStart := coStart.Add(2 * time.Millisecond)
	cartEnd := cartStart.Add(cartDur)

	invStart := coStart.Add(2 * time.Millisecond)
	dbStart := invStart.Add(2 * time.Millisecond)
	dbEnd := dbStart.Add(dbDur)
	invEnd := dbEnd.Add(invSvcDur)

	afterFanout := invEnd
	if cartEnd.After(afterFanout) {
		afterFanout = cartEnd
	}

	payStart := afterFanout.Add(1 * time.Millisecond)
	totalPayEnd := payStart
	for r := 0; r < retries; r++ {
		totalPayEnd = totalPayEnd.Add(payDur)
	}
	coEnd := totalPayEnd.Add(3 * time.Millisecond)
	gwEnd := coEnd.Add(2 * time.Millisecond)

	// Emit OTel spans with exact causal ParentSpanIDs via Context.
	ctxGW, gwSpan := m.tracers["api-gateway"].Start(ctx, "POST /api/v1/checkout",
		trace.WithTimestamp(t0),
		trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(attribute.String("http.route", "/api/v1/checkout")),
	)
	tid := gwSpan.SpanContext().TraceID().String()

	_, authSpan := m.tracers["auth-service"].Start(ctxGW, "VerifyToken",
		trace.WithTimestamp(t0.Add(2*time.Millisecond)),
		trace.WithSpanKind(trace.SpanKindServer),
	)
	authSpan.End(trace.WithTimestamp(authEnd))

	ctxCO, coSpan := m.tracers["checkout-service"].Start(ctxGW, "PlaceOrder",
		trace.WithTimestamp(coStart),
		trace.WithSpanKind(trace.SpanKindServer),
	)

	_, cartSpan := m.tracers["cart-service"].Start(ctxCO, "GetCart",
		trace.WithTimestamp(cartStart),
		trace.WithSpanKind(trace.SpanKindClient),
	)
	cartSpan.End(trace.WithTimestamp(cartEnd))

	ctxInv, invSpan := m.tracers["inventory-service"].Start(ctxCO, "ReserveStock",
		trace.WithTimestamp(invStart),
		trace.WithSpanKind(trace.SpanKindServer),
	)

	_, dbSpan := m.tracers["inventory-db"].Start(ctxInv, "UPDATE inventory_stock",
		trace.WithTimestamp(dbStart),
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("db.system", "postgresql")),
	)
	if timeoutErr {
		dbSpan.SetStatus(codes.Error, "query exceeded deadline")
	}
	dbSpan.End(trace.WithTimestamp(dbEnd))
	if timeoutErr {
		invSpan.SetStatus(codes.Error, "upstream timeout")
		invSpan.SetAttributes(attribute.Int("http.status_code", 504))
	}
	invSpan.End(trace.WithTimestamp(invEnd))

	curPay := payStart
	for r := 0; r < retries; r++ {
		_, paySpan := m.tracers["payment-service"].Start(ctxCO, "ChargeCard",
			trace.WithTimestamp(curPay),
			trace.WithSpanKind(trace.SpanKindClient),
		)
		if payErr {
			paySpan.SetStatus(codes.Error, "payment gateway 502")
			paySpan.SetAttributes(attribute.Int("http.status_code", 500))
		}
		curPay = curPay.Add(payDur)
		paySpan.End(trace.WithTimestamp(curPay))
	}

	if payErr || timeoutErr {
		coSpan.SetStatus(codes.Error, "downstream failure")
		gwSpan.SetStatus(codes.Error, "checkout failed")
		gwSpan.SetAttributes(attribute.Int("http.status_code", 500))
	} else {
		gwSpan.SetAttributes(attribute.Int("http.status_code", 200))
	}
	coSpan.End(trace.WithTimestamp(coEnd))
	gwSpan.End(trace.WithTimestamp(gwEnd))

	return tid, isFaulty
}

func (m *Mesh) emitAITrace(ctx context.Context, rng *rand.Rand, sc FaultScenario, t0 time.Time) (string, bool) {
	isFaulty := false
	vecDur := time.Duration(15+rng.Intn(10)) * time.Millisecond
	ttft := time.Duration(65+rng.Intn(30)) * time.Millisecond
	decode := time.Duration(45+rng.Intn(20)) * time.Millisecond

	if sc == ScenarioGenAIPrefill {
		ttft = time.Duration(850+rng.Intn(200)) * time.Millisecond
		isFaulty = true
	}

	llmDur := ttft + decode
	vecStart := t0.Add(3 * time.Millisecond)
	vecEnd := vecStart.Add(vecDur)
	llmStart := vecEnd.Add(2 * time.Millisecond)
	llmEnd := llmStart.Add(llmDur)
	aiEnd := llmEnd.Add(3 * time.Millisecond)
	gwEnd := aiEnd.Add(2 * time.Millisecond)

	ctxGW, gwSpan := m.tracers["api-gateway"].Start(ctx, "POST /api/v1/advisor",
		trace.WithTimestamp(t0),
		trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(attribute.String("http.route", "/api/v1/advisor"), attribute.Int("http.status_code", 200)),
	)
	tid := gwSpan.SpanContext().TraceID().String()

	ctxAI, aiSpan := m.tracers["ai-advisor"].Start(ctxGW, "GenerateRecommendation",
		trace.WithTimestamp(t0.Add(2*time.Millisecond)),
		trace.WithSpanKind(trace.SpanKindServer),
	)

	_, vecSpan := m.tracers["vector-db"].Start(ctxAI, "SimilaritySearch",
		trace.WithTimestamp(vecStart),
		trace.WithSpanKind(trace.SpanKindClient),
	)
	vecSpan.End(trace.WithTimestamp(vecEnd))

	_, llmSpan := m.tracers["ai-advisor"].Start(ctxAI, "gen_ai.chat.completions",
		trace.WithTimestamp(llmStart),
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("gen_ai.system", "openai"),
			attribute.String("gen_ai.request.model", "gpt-4o"),
			attribute.Int64("gen_ai.usage.input_tokens", 512),
			attribute.Int64("gen_ai.usage.output_tokens", 128),
			attribute.Int64("gen_ai.server.time_to_first_token", ttft.Nanoseconds()),
			attribute.String("gen_ai.response.finish_reasons", "stop"),
		),
	)
	llmSpan.End(trace.WithTimestamp(llmEnd))
	aiSpan.End(trace.WithTimestamp(aiEnd))
	gwSpan.End(trace.WithTimestamp(gwEnd))

	return tid, isFaulty
}

// FlushAndClose flushes all OTel TracerProviders cleanly.
func (m *Mesh) FlushAndClose(ctx context.Context) {
	for _, tp := range m.providers {
		_ = tp.ForceFlush(ctx)
		_ = tp.Shutdown(ctx)
	}
}
