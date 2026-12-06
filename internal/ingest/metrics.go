package ingest

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Metrics holds Prometheus instrumentation for the OTLP ingestion pipeline.
type Metrics struct {
	SpansIngested  prometheus.Counter
	SpansShed      prometheus.Counter
	QueueFillRatio prometheus.Gauge
	IngestLatency  prometheus.Histogram
}

// NewMetrics registers ingestion Prometheus metrics against reg (or default if nil).
func NewMetrics(reg prometheus.Registerer) *Metrics {
	if reg == nil {
		reg = prometheus.DefaultRegisterer
	}
	f := promauto.With(reg)
	return &Metrics{
		SpansIngested: f.NewCounter(prometheus.CounterOpts{
			Name: "tracepulse_spans_ingested_total",
			Help: "Total number of spans accepted into the TracePulse ingestion ring buffer.",
		}),
		SpansShed: f.NewCounter(prometheus.CounterOpts{
			Name: "tracepulse_spans_shed_total",
			Help: "Total number of spans shed due to bounded ring-buffer backpressure.",
		}),
		QueueFillRatio: f.NewGauge(prometheus.GaugeOpts{
			Name: "tracepulse_ingest_queue_fill_ratio",
			Help: "Current fill ratio (0.0-1.0) of the bounded ingestion ring buffer.",
		}),
		IngestLatency: f.NewHistogram(prometheus.HistogramOpts{
			Name:    "tracepulse_ingest_latency_seconds",
			Help:    "OTLP ExportTraceServiceRequest decode and enqueue latency in seconds.",
			Buckets: []float64{0.00005, 0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.05},
		}),
	}
}
