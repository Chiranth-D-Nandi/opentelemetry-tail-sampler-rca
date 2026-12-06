package intern

import (
	"fmt"
	"sync"
	"testing"
)

func TestInternTableDeduplicationAndConcurrency(t *testing.T) {
	tbl := NewTable()

	if id := tbl.Intern(""); id != EmptyID {
		t.Fatalf("expected EmptyID for empty string, got %d", id)
	}
	if s := tbl.Resolve(EmptyID); s != "" {
		t.Fatalf("expected empty string for EmptyID, got %q", s)
	}
	if s := tbl.Resolve(ID(99999)); s != "" {
		t.Fatalf("expected empty string for unknown ID, got %q", s)
	}

	id1 := tbl.Intern("checkout-service")
	id2 := tbl.Intern("checkout-service")
	if id1 == EmptyID || id1 != id2 {
		t.Fatalf("expected identical non-zero IDs, got %d and %d", id1, id2)
	}
	if got := tbl.Resolve(id1); got != "checkout-service" {
		t.Fatalf("Resolve(%d) = %q, want checkout-service", id1, got)
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				key := fmt.Sprintf("op-%d-%d", gid%2, i%25)
				id := tbl.Intern(key)
				if tbl.Resolve(id) != key {
					t.Errorf("mismatch for %s", key)
				}
			}
		}(g)
	}
	wg.Wait()
}
