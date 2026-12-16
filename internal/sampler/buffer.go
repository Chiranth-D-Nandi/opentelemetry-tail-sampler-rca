package sampler

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/tracepulse/tracepulse/internal/model"
)

const numShards = 64

// TraceEntry holds all in-flight spans for a single TraceID inside a shard.
type TraceEntry struct {
	TraceID       [16]byte
	Spans         []*model.Span
	Bytes         int64
	FirstSeen     time.Time
	RootSeenAt    time.Time
	HasRoot       bool
	HasError      bool
	HasForce      bool
	HasGenAIAnom  bool
}

type bufferShard struct {
	mu      sync.Mutex
	entries map[[16]byte]*TraceEntry
	bytes   int64
}

// TraceBuffer is a 64-shard, lock-striped TTL ring buffer with hard memory
// watermarks and priority eviction (healthy traces evicted before error/anomalous traces).
type TraceBuffer struct {
	shards          [numShards]bufferShard
	maxBytes        int64
	assemblyWindow  time.Duration
	rootGraceWindow time.Duration

	totalBytes    atomic.Int64
	activeTraces  atomic.Int64
	evictedTraces atomic.Uint64
}

// NewTraceBuffer creates a sharded TraceBuffer bounded by maxBytes.
func NewTraceBuffer(maxBytes int64, assemblyWindow, rootGrace time.Duration) *TraceBuffer {
	if maxBytes <= 0 {
		maxBytes = 128 * 1024 * 1024
	}
	if assemblyWindow <= 0 {
		assemblyWindow = 5 * time.Second
	}
	if rootGrace <= 0 {
		rootGrace = 500 * time.Millisecond
	}
	tb := &TraceBuffer{
		maxBytes:        maxBytes,
		assemblyWindow:  assemblyWindow,
		rootGraceWindow: rootGrace,
	}
	for i := range tb.shards {
		tb.shards[i].entries = make(map[[16]byte]*TraceEntry, 64)
	}
	return tb
}

func shardIndex(traceID [16]byte) uint64 {
	return xxhash.Sum64(traceID[:]) & (numShards - 1)
}

// Add inserts a span into the appropriate shard. If adding the span would exceed
// maxBytes, healthy traces in that shard are evicted first (priority shedding).
func (tb *TraceBuffer) Add(sp *model.Span, now time.Time) {
	spBytes := sp.EstimatedBytes()
	idx := shardIndex(sp.TraceID)
	sh := &tb.shards[idx]

	sh.mu.Lock()
	// Enforce global memory ceiling via priority eviction inside this shard.
	if tb.totalBytes.Load()+spBytes > tb.maxBytes {
		tb.evictPriorityLocked(sh, spBytes)
	}

	entry, ok := sh.entries[sp.TraceID]
	if !ok {
		entry = &TraceEntry{
			TraceID:   sp.TraceID,
			Spans:     make([]*model.Span, 0, 8),
			FirstSeen: now,
		}
		sh.entries[sp.TraceID] = entry
		tb.activeTraces.Add(1)
	}

	entry.Spans = append(entry.Spans, sp)
	entry.Bytes += spBytes
	sh.bytes += spBytes
	tb.totalBytes.Add(spBytes)

	if sp.IsRoot() && !entry.HasRoot {
		entry.HasRoot = true
		entry.RootSeenAt = now
	}
	if sp.IsError() {
		entry.HasError = true
	}
	if sp.Flags&model.FlagForceSample != 0 {
		entry.HasForce = true
	}
	if sp.Flags&(model.FlagGenAIError|model.FlagTokenBudgetExceeded|model.FlagToolRetryLoop) != 0 {
		entry.HasGenAIAnom = true
	}
	sh.mu.Unlock()
}

// evictPriorityLocked evicts healthy traces first to free at least neededBytes.
// Only if no healthy trace exists will it evict the oldest anomalous trace.
func (tb *TraceBuffer) evictPriorityLocked(sh *bufferShard, neededBytes int64) {
	var freed int64
	for freed < neededBytes && len(sh.entries) > 0 {
		var victimKey [16]byte
		var victim *TraceEntry
		foundHealthy := false

		for k, e := range sh.entries {
			isProtected := e.HasError || e.HasForce || e.HasGenAIAnom
			if !isProtected {
				if !foundHealthy || e.FirstSeen.Before(victim.FirstSeen) {
					victim = e
					victimKey = k
					foundHealthy = true
				}
			} else if !foundHealthy {
				if victim == nil || e.FirstSeen.Before(victim.FirstSeen) {
					victim = e
					victimKey = k
				}
			}
		}

		if victim == nil {
			break
		}

		delete(sh.entries, victimKey)
		sh.bytes -= victim.Bytes
		tb.totalBytes.Add(-victim.Bytes)
		tb.activeTraces.Add(-1)
		tb.evictedTraces.Add(1)
		freed += victim.Bytes

		for _, sp := range victim.Spans {
			model.ReleaseSpan(sp)
		}
	}
}

// DrainReady removes and returns all traces whose assembly window or root grace
// period has elapsed as of now. If forceAll is true (e.g. during graceful shutdown),
// all buffered traces are drained immediately.
func (tb *TraceBuffer) DrainReady(now time.Time, forceAll bool) []*TraceEntry {
	var ready []*TraceEntry
	for i := 0; i < numShards; i++ {
		sh := &tb.shards[i]
		sh.mu.Lock()
		for k, e := range sh.entries {
			isReady := forceAll ||
				now.Sub(e.FirstSeen) >= tb.assemblyWindow ||
				(e.HasRoot && now.Sub(e.RootSeenAt) >= tb.rootGraceWindow)
			if isReady {
				delete(sh.entries, k)
				sh.bytes -= e.Bytes
				tb.totalBytes.Add(-e.Bytes)
				tb.activeTraces.Add(-1)
				ready = append(ready, e)
			}
		}
		sh.mu.Unlock()
	}
	return ready
}

// Stats returns current buffer bytes, active trace count, and total evicted traces.
func (tb *TraceBuffer) Stats() (bytes int64, traces int64, evicted uint64) {
	return tb.totalBytes.Load(), tb.activeTraces.Load(), tb.evictedTraces.Load()
}

// Reset drains and releases all buffered traces and zeroes buffer accounting.
func (tb *TraceBuffer) Reset() {
	for i := 0; i < numShards; i++ {
		sh := &tb.shards[i]
		sh.mu.Lock()
		for _, e := range sh.entries {
			for _, sp := range e.Spans {
				model.ReleaseSpan(sp)
			}
		}
		sh.entries = make(map[[16]byte]*TraceEntry, 64)
		sh.bytes = 0
		sh.mu.Unlock()
	}
	tb.totalBytes.Store(0)
	tb.activeTraces.Store(0)
	tb.evictedTraces.Store(0)
}
