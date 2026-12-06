package intern

import (
	"sync"
	"sync/atomic"
)

// ID is a compact 32-bit identifier for an interned string.
// Zero represents the empty string "".
type ID uint32

const EmptyID ID = 0

// Table is a concurrent, lock-striped string interning table.
// High-repetition OTLP fields (service.name, span.name, http.route, gen_ai.request.model)
// are mapped to compact uint32 IDs to avoid per-span string allocations and reduce
// heap retention in the trace assembly buffer.
type Table struct {
	shards [64]shard
	mu     sync.RWMutex
	byID   []string
	nextID atomic.Uint32
}

type shard struct {
	mu sync.RWMutex
	m  map[string]ID
}

// NewTable initializes a new string interning table with ID 0 reserved for "".
func NewTable() *Table {
	t := &Table{
		byID: make([]string, 1, 1024),
	}
	t.byID[0] = ""
	t.nextID.Store(1)
	for i := range t.shards {
		t.shards[i].m = make(map[string]ID, 64)
	}
	return t
}

// Intern returns the compact ID for s, allocating a new ID if s is not yet present.
// The fast path uses a shard read-lock and avoids heap allocation when s is already interned.
func (t *Table) Intern(s string) ID {
	if s == "" {
		return EmptyID
	}
	idx := fnv1a32(s) & 63
	sh := &t.shards[idx]

	sh.mu.RLock()
	if id, ok := sh.m[s]; ok {
		sh.mu.RUnlock()
		return id
	}
	sh.mu.RUnlock()

	sh.mu.Lock()
	if id, ok := sh.m[s]; ok {
		sh.mu.Unlock()
		return id
	}
	// Clone string to avoid pinning a large protobuf/network backing buffer.
	owned := string(append([]byte(nil), s...))
	id := ID(t.nextID.Add(1) - 1)

	// Publish to byID before exposing id in sh.m so concurrent Resolve(id)
	// never observes an unpopulated slot.
	t.mu.Lock()
	if int(id) >= len(t.byID) {
		newCap := len(t.byID) * 2
		if newCap <= int(id) {
			newCap = int(id) + 1
		}
		grown := make([]string, int(id)+1, newCap)
		copy(grown, t.byID)
		t.byID = grown
	}
	t.byID[id] = owned
	t.mu.Unlock()

	sh.m[owned] = id
	sh.mu.Unlock()

	return id
}

// Resolve returns the string associated with id, or "" if unknown.
func (t *Table) Resolve(id ID) string {
	if id == EmptyID {
		return ""
	}
	t.mu.RLock()
	var s string
	if int(id) < len(t.byID) {
		s = t.byID[id]
	}
	t.mu.RUnlock()
	return s
}

// Len returns the number of interned strings (including empty string at index 0).
func (t *Table) Len() int {
	return int(t.nextID.Load())
}

func fnv1a32(s string) uint32 {
	const (
		offset32 = 2166136261
		prime32  = 16777619
	)
	var h uint32 = offset32
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= prime32
	}
	return h
}
