package stats

import (
	"sync"
	"testing"

	"github.com/tracepulse/tracepulse/internal/intern"
)

func TestCUSUMStepFunctionDetectionAndRecovery(t *testing.T) {
	tests := []struct {
		name           string
		baselineMs     float64
		warmupSamples  int
		stepMs         float64
		stepSamples    int
		recoverySamples int
		wantAlertAtEnd bool
	}{
		{
			name:            "sustained 3x latency step triggers CUSUM",
			baselineMs:      20.0,
			warmupSamples:   40,
			stepMs:          65.0,
			stepSamples:     10,
			recoverySamples: 0,
			wantAlertAtEnd:  true,
		},
		{
			name:            "minor jitter within 0.5 sigma does not trigger CUSUM",
			baselineMs:      20.0,
			warmupSamples:   40,
			stepMs:          21.5,
			stepSamples:     20,
			recoverySamples: 0,
			wantAlertAtEnd:  false,
		},
		{
			name:            "CUSUM recovers after latency returns to baseline",
			baselineMs:      20.0,
			warmupSamples:   40,
			stepMs:          65.0,
			stepSamples:     10,
			recoverySamples: 45,
			wantAlertAtEnd:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tr := NewTracker()
			svc := intern.ID(1)
			op := intern.ID(2)

			// Warm up with slight realistic variance (+/- 2ms).
			for i := 0; i < tc.warmupSamples; i++ {
				jitter := float64((i%5)-2) * 1.0
				tr.RecordSpan(svc, op, int64((tc.baselineMs+jitter)*1e6), false)
			}
			snap, ok := tr.Get(svc, op)
			if !ok {
				t.Fatalf("expected snapshot after warmup")
			}
			if snap.CUSUMAlert {
				t.Fatalf("unexpected CUSUMAlert during healthy warmup (score=%.2f)", snap.CUSUMScore)
			}

			// Inject step function.
			triggeredAt := -1
			for i := 0; i < tc.stepSamples; i++ {
				tr.RecordSpan(svc, op, int64(tc.stepMs*1e6), false)
				s, _ := tr.Get(svc, op)
				if s.CUSUMAlert && triggeredAt == -1 {
					triggeredAt = i
				}
			}
			if tc.wantAlertAtEnd && triggeredAt == -1 {
				s, _ := tr.Get(svc, op)
				t.Fatalf("expected CUSUMAlert to trigger on step to %.1fms (score=%.2f, ewma=%.2f, std=%.2f)",
					tc.stepMs, s.CUSUMScore, s.EWMAMs, s.StdDevMs)
			}

			// Optional recovery phase.
			for i := 0; i < tc.recoverySamples; i++ {
				tr.RecordSpan(svc, op, int64(tc.baselineMs*1e6), false)
			}

			finalSnap, _ := tr.Get(svc, op)
			if finalSnap.CUSUMAlert != tc.wantAlertAtEnd {
				t.Fatalf("final CUSUMAlert = %v, want %v (score=%.2f)",
					finalSnap.CUSUMAlert, tc.wantAlertAtEnd, finalSnap.CUSUMScore)
			}
		})
	}
}

func TestHistogramQuantilesAndConcurrency(t *testing.T) {
	tr := NewTracker()
	svc := intern.ID(10)
	op := intern.ID(20)

	// Record 95 fast spans (10ms) and 5 slow spans (200ms).
	for i := 0; i < 95; i++ {
		tr.RecordSpan(svc, op, 10*1e6, false)
	}
	for i := 0; i < 5; i++ {
		tr.RecordSpan(svc, op, 200*1e6, true)
	}

	snap, ok := tr.Get(svc, op)
	if !ok {
		t.Fatalf("missing snapshot")
	}
	if snap.P50Ms < 8 || snap.P50Ms > 15 {
		t.Fatalf("unexpected P50Ms: %.2f", snap.P50Ms)
	}
	if snap.P99Ms < 150 {
		t.Fatalf("expected P99Ms >= 150ms, got %.2f", snap.P99Ms)
	}

	// Concurrent stress test for -race.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				tr.RecordSpan(intern.ID(id%3+1), intern.ID(i%4+1), int64((10+i%50)*1e6), i%20 == 0)
				tr.RecordTraceSpanCount(intern.ID(id%3+1), intern.ID(i%4+1), 5)
				_, _ = tr.Get(intern.ID(id%3+1), intern.ID(i%4+1))
			}
		}(g)
	}
	wg.Wait()
	if tr.TrackedOperations() == 0 {
		t.Fatalf("expected TrackedOperations > 0")
	}
}
