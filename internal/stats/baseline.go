package stats

import (
	"math"
	"sync"
	"sync/atomic"

	"github.com/tracepulse/tracepulse/internal/intern"
)

// Key uniquely identifies a (service, operation) pair using interned IDs.
type Key struct {
	ServiceID   intern.ID
	OperationID intern.ID
}

// Snapshot is an immutable point-in-time view of a (service, operation) baseline.
type Snapshot struct {
	ServiceID    intern.ID
	OperationID  intern.ID
	Count        uint64
	ErrorRate    float64
	P50Ms        float64
	P95Ms        float64
	P99Ms        float64
	EWMAMs       float64
	StdDevMs     float64
	CUSUMScore   float64
	CUSUMAlert   bool
	AvgSpanCount float64
}

// logHist is a fixed-bucket logarithmic histogram covering 0.01 ms (10 us) to ~65,536 ms.
// Zero heap allocations on Record().
const (
	numBuckets   = 64
	minBucketMs  = 0.01
	bucketGrowth = 1.26 // 0.01 * 1.26^63 ≈ 21,000 ms; last bucket is +Inf
)

var bucketUpperBounds [numBuckets]float64

func init() {
	v := minBucketMs
	for i := 0; i < numBuckets-1; i++ {
		bucketUpperBounds[i] = v
		v *= bucketGrowth
	}
	bucketUpperBounds[numBuckets-1] = math.Inf(1)
}

func bucketIndex(ms float64) int {
	if ms <= minBucketMs {
		return 0
	}
	// Fast binary search over 64 fixed bounds.
	lo, hi := 0, numBuckets-1
	for lo < hi {
		mid := (lo + hi) >> 1
		if bucketUpperBounds[mid] < ms {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

// opBaseline tracks streaming quantiles, EWMA, and one-sided CUSUM drift for one (service, op).
type opBaseline struct {
	mu           sync.RWMutex
	buckets      [numBuckets]float64
	totalWeight  float64
	count        uint64
	ewmaMs       float64
	ewmaVar      float64
	errEWMA      float64
	spanCntEWMA  float64
	cusumPos     float64
	cusumAlert   bool
	decayCounter uint64
}

func (b *opBaseline) record(durationMs float64, isError bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.count++
	b.decayCounter++

	// Exponentially decay histogram every 512 samples to adapt to workload shifts.
	if b.decayCounter&511 == 0 {
		var sum float64
		for i := range b.buckets {
			b.buckets[i] *= 0.5
			sum += b.buckets[i]
		}
		b.totalWeight = sum
	}

	idx := bucketIndex(durationMs)
	b.buckets[idx] += 1.0
	b.totalWeight += 1.0

	const alpha = 0.05
	const errAlpha = 0.02

	if b.count == 1 {
		b.ewmaMs = durationMs
		b.ewmaVar = (durationMs * 0.25) * (durationMs * 0.25)
		if b.ewmaVar < 1.0 {
			b.ewmaVar = 1.0
		}
	} else {
		// One-sided CUSUM drift detection against current baseline mean/std
		// after a brief warmup of 20 samples.
		if b.count > 20 {
			std := math.Sqrt(b.ewmaVar)
			if std < 1.0 {
				std = 1.0
			}
			z := (durationMs - b.ewmaMs) / std
			// Slack k = 0.5 sigma, alarm threshold h = 4.5 sigma
			b.cusumPos = math.Max(0, b.cusumPos+z-0.5)
			if b.cusumPos > 4.5 {
				b.cusumAlert = true
			} else if b.cusumPos < 1.5 {
				b.cusumAlert = false
			}
			// Cap CUSUM accumulator so it recovers smoothly after an incident resolves.
			if b.cusumPos > 12.0 {
				b.cusumPos = 12.0
			}
		}

		diff := durationMs - b.ewmaMs
		b.ewmaMs += alpha * diff
		b.ewmaVar = (1-alpha)*b.ewmaVar + alpha*diff*diff
	}

	errVal := 0.0
	if isError {
		errVal = 1.0
	}
	b.errEWMA = (1-errAlpha)*b.errEWMA + errAlpha*errVal
}

func (b *opBaseline) recordSpanCount(n int) {
	b.mu.Lock()
	if b.spanCntEWMA == 0 {
		b.spanCntEWMA = float64(n)
	} else {
		b.spanCntEWMA = 0.95*b.spanCntEWMA + 0.05*float64(n)
	}
	b.mu.Unlock()
}

func (b *opBaseline) quantileLocked(q float64) float64 {
	if b.totalWeight <= 0 {
		return 0
	}
	target := q * b.totalWeight
	var cum float64
	for i := 0; i < numBuckets; i++ {
		cum += b.buckets[i]
		if cum >= target {
			if i == numBuckets-1 {
				return bucketUpperBounds[numBuckets-2] * bucketGrowth
			}
			return bucketUpperBounds[i]
		}
	}
	return bucketUpperBounds[numBuckets-2]
}

func (b *opBaseline) snapshot(k Key) Snapshot {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return Snapshot{
		ServiceID:    k.ServiceID,
		OperationID:  k.OperationID,
		Count:        b.count,
		ErrorRate:    b.errEWMA,
		P50Ms:        b.quantileLocked(0.50),
		P95Ms:        b.quantileLocked(0.95),
		P99Ms:        b.quantileLocked(0.99),
		EWMAMs:       b.ewmaMs,
		StdDevMs:     math.Sqrt(b.ewmaVar),
		CUSUMScore:   b.cusumPos,
		CUSUMAlert:   b.cusumAlert,
		AvgSpanCount: b.spanCntEWMA,
	}
}

// Tracker maintains streaming baselines across all observed (service, operation) pairs
// using 64 lock-striped shards.
type Tracker struct {
	shards [64]trackerShard
	ops    atomic.Int64
}

type trackerShard struct {
	mu sync.RWMutex
	m  map[Key]*opBaseline
}

// NewTracker creates a new sharded streaming baseline tracker.
func NewTracker() *Tracker {
	t := &Tracker{}
	for i := range t.shards {
		t.shards[i].m = make(map[Key]*opBaseline, 32)
	}
	return t
}

func (t *Tracker) getOrCreate(k Key) *opBaseline {
	idx := (uint32(k.ServiceID)*2654435761 ^ uint32(k.OperationID)*2246822519) & 63
	sh := &t.shards[idx]

	sh.mu.RLock()
	b, ok := sh.m[k]
	sh.mu.RUnlock()
	if ok {
		return b
	}

	sh.mu.Lock()
	b, ok = sh.m[k]
	if !ok {
		b = &opBaseline{}
		sh.m[k] = b
		t.ops.Add(1)
	}
	sh.mu.Unlock()
	return b
}

// RecordSpan updates the streaming histogram, EWMA, and CUSUM state for (svc, op).
func (t *Tracker) RecordSpan(svc, op intern.ID, durationNs int64, isError bool) {
	ms := float64(durationNs) / 1e6
	if ms < 0 {
		ms = 0
	}
	t.getOrCreate(Key{ServiceID: svc, OperationID: op}).record(ms, isError)
}

// RecordTraceSpanCount updates the expected span count for a root (svc, op).
func (t *Tracker) RecordTraceSpanCount(svc, op intern.ID, spanCount int) {
	t.getOrCreate(Key{ServiceID: svc, OperationID: op}).recordSpanCount(spanCount)
}

// Get returns a Snapshot for (svc, op) and whether it has been observed.
func (t *Tracker) Get(svc, op intern.ID) (Snapshot, bool) {
	k := Key{ServiceID: svc, OperationID: op}
	idx := (uint32(k.ServiceID)*2654435761 ^ uint32(k.OperationID)*2246822519) & 63
	sh := &t.shards[idx]
	sh.mu.RLock()
	b, ok := sh.m[k]
	sh.mu.RUnlock()
	if !ok {
		return Snapshot{}, false
	}
	return b.snapshot(k), true
}

// TrackedOperations returns the number of distinct (service, operation) pairs tracked.
func (t *Tracker) TrackedOperations() int64 {
	return t.ops.Load()
}

// Reset clears all per-(service, operation) baselines, histograms, EWMA, and CUSUM state.
func (t *Tracker) Reset() {
	for i := range t.shards {
		sh := &t.shards[i]
		sh.mu.Lock()
		sh.m = make(map[Key]*opBaseline, 32)
		sh.mu.Unlock()
	}
	t.ops.Store(0)
}
