package ingest

import (
	"sync/atomic"
	"time"

	"github.com/tracepulse/tracepulse/internal/model"
)

// BackpressurePolicy defines what the bounded ingestion ring buffer does when full.
type BackpressurePolicy int

const (
	PolicyShedHealthyFirst BackpressurePolicy = iota
	PolicyDropNewest
	PolicyBlockWithTimeout
)

func (p BackpressurePolicy) String() string {
	switch p {
	case PolicyShedHealthyFirst:
		return "SHED_HEALTHY_FIRST"
	case PolicyDropNewest:
		return "DROP_NEWEST"
	case PolicyBlockWithTimeout:
		return "BLOCK_WITH_TIMEOUT"
	default:
		return "UNKNOWN"
	}
}

// RingBuffer is a bounded, high-throughput span queue between the OTLP receivers
// and the tail-sampling workers. It reserves a small priority lane for error /
// force-sampled spans so healthy burst traffic never starves fault telemetry.
type RingBuffer struct {
	normalCh chan *model.Span
	prioCh   chan *model.Span
	policy   BackpressurePolicy
	timeout  time.Duration

	ingested atomic.Uint64
	shed     atomic.Uint64
}

// NewRingBuffer creates a bounded RingBuffer with total capacity cap.
// 12.5% of capacity is reserved for priority (error/GenAI-error/force-sample) spans.
func NewRingBuffer(cap int, policy BackpressurePolicy, blockTimeout time.Duration) *RingBuffer {
	if cap < 64 {
		cap = 64
	}
	prioCap := cap / 8
	if prioCap < 16 {
		prioCap = 16
	}
	normCap := cap - prioCap
	return &RingBuffer{
		normalCh: make(chan *model.Span, normCap),
		prioCh:   make(chan *model.Span, prioCap),
		policy:   policy,
		timeout:  blockTimeout,
	}
}

// Push enqueues a span according to the configured backpressure policy.
// Returns true if enqueued, false if shed (in which case the caller should release the span).
func (r *RingBuffer) Push(s *model.Span) bool {
	isPrio := s.IsError() || (s.Flags&(model.FlagForceSample|model.FlagGenAIError|model.FlagToolRetryLoop) != 0)

	if isPrio && r.policy == PolicyShedHealthyFirst {
		select {
		case r.prioCh <- s:
			r.ingested.Add(1)
			return true
		default:
			// Priority lane full; try normal lane before dropping.
			select {
			case r.normalCh <- s:
				r.ingested.Add(1)
				return true
			default:
				r.shed.Add(1)
				return false
			}
		}
	}

	switch r.policy {
	case PolicyBlockWithTimeout:
		select {
		case r.normalCh <- s:
			r.ingested.Add(1)
			return true
		default:
			timer := time.NewTimer(r.timeout)
			defer timer.Stop()
			select {
			case r.normalCh <- s:
				r.ingested.Add(1)
				return true
			case <-timer.C:
				r.shed.Add(1)
				return false
			}
		}
	default: // PolicyShedHealthyFirst (for non-prio) or PolicyDropNewest
		select {
		case r.normalCh <- s:
			r.ingested.Add(1)
			return true
		default:
			r.shed.Add(1)
			return false
		}
	}
}

// Pop retrieves the next span, prioritizing the priority lane, or returns (nil, false)
// when stopCh is closed and both lanes are drained.
func (r *RingBuffer) Pop(stopCh <-chan struct{}) (*model.Span, bool) {
	// Fast non-blocking check on priority lane first.
	select {
	case s := <-r.prioCh:
		return s, true
	default:
	}

	select {
	case s := <-r.prioCh:
		return s, true
	case s := <-r.normalCh:
		return s, true
	case <-stopCh:
		// Drain remaining spans before exiting.
		select {
		case s := <-r.prioCh:
			return s, true
		case s := <-r.normalCh:
			return s, true
		default:
			return nil, false
		}
	}
}

// FillRatio returns current queue utilization in [0.0, 1.0].
func (r *RingBuffer) FillRatio() float64 {
	used := len(r.normalCh) + len(r.prioCh)
	total := cap(r.normalCh) + cap(r.prioCh)
	if total == 0 {
		return 0
	}
	return float64(used) / float64(total)
}

// Stats returns total ingested and shed span counts.
func (r *RingBuffer) Stats() (ingested, shed uint64) {
	return r.ingested.Load(), r.shed.Load()
}

// Reset drains any queued spans (returning them to the pool) and zeroes counters.
func (r *RingBuffer) Reset() {
	for {
		select {
		case sp := <-r.prioCh:
			model.ReleaseSpan(sp)
		default:
			goto drainNormal
		}
	}
drainNormal:
	for {
		select {
		case sp := <-r.normalCh:
			model.ReleaseSpan(sp)
		default:
			r.ingested.Store(0)
			r.shed.Store(0)
			return
		}
	}
}
