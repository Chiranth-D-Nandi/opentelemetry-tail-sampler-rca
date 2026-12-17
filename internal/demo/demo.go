package demo

import (
	"context"
	"log"
	"math/rand"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tracepulse/tracepulse/testbed"
)

// RateLimiter implements a simple per-IP hourly token bucket for mutating demo endpoints.
type RateLimiter struct {
	mu      sync.Mutex
	maxPerH int
	buckets map[string]*ipBucket
}

type ipBucket struct {
	tokens    int
	lastReset time.Time
}

// NewRateLimiter creates a per-IP hourly rate limiter.
func NewRateLimiter(maxPerHour int) *RateLimiter {
	if maxPerHour <= 0 {
		maxPerHour = 10
	}
	return &RateLimiter{
		maxPerH: maxPerHour,
		buckets: make(map[string]*ipBucket),
	}
}

// Allow returns true if ip has remaining quota for the current hour.
func (rl *RateLimiter) Allow(ip string) bool {
	now := time.Now()
	rl.mu.Lock()
	defer rl.mu.Unlock()

	b, ok := rl.buckets[ip]
	if !ok {
		rl.buckets[ip] = &ipBucket{tokens: rl.maxPerH - 1, lastReset: now}
		return true
	}
	if now.Sub(b.lastReset) >= time.Hour {
		b.tokens = rl.maxPerH - 1
		b.lastReset = now
		return true
	}
	if b.tokens <= 0 {
		return false
	}
	b.tokens--
	return true
}

// ClientIP extracts the client IP from RemoteAddr, only consulting X-Forwarded-For
// when TRUSTED_PROXY=true is explicitly configured.
func ClientIP(r *http.Request) string {
	if os.Getenv("TRUSTED_PROXY") == "true" {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if ip := strings.TrimSpace(parts[len(parts)-1]); ip != "" {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

// Controller manages the in-binary demo mesh simulator, chaos injection, and overload flood.
type Controller struct {
	mesh        *testbed.Mesh
	otlpTarget  string
	bgSpansPS   int
	readOnly    bool
	resetToken  string
	chaosLimiter *RateLimiter
	floodLimiter *RateLimiter
	resetLimiter *RateLimiter

	floodActive atomic.Bool
	chaosUntil  atomic.Int64 // UnixNano
	stopCh      chan struct{}
	doneCh      chan struct{}
}

// NewController initializes the in-binary demo mesh emitting real OTLP spans to otlpTarget.
func NewController(ctx context.Context, otlpTarget string, bgSpansPS int, readOnly bool, resetToken string) (*Controller, error) {
	if bgSpansPS <= 0 {
		bgSpansPS = 100
	}
	mesh, err := testbed.NewMesh(ctx, otlpTarget)
	if err != nil {
		return nil, err
	}
	c := &Controller{
		mesh:         mesh,
		otlpTarget:   otlpTarget,
		bgSpansPS:    bgSpansPS,
		readOnly:     readOnly,
		resetToken:   resetToken,
		chaosLimiter: NewRateLimiter(10),
		floodLimiter: NewRateLimiter(10),
		resetLimiter: NewRateLimiter(10),
		stopCh:       make(chan struct{}),
		doneCh:       make(chan struct{}),
	}
	go c.runLoop()
	return c, nil
}

func (c *Controller) runLoop() {
	defer close(c.doneCh)
	// Each trace emits ~6-7 spans on average, so 15 traces/sec ≈ 100 spans/sec.
	tracesPerSec := c.bgSpansPS / 7
	if tracesPerSec < 5 {
		tracesPerSec = 5
	}
	interval := time.Second / time.Duration(tracesPerSec)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	var seq int
	for {
		select {
		case <-c.stopCh:
			return
		case <-ticker.C:
			seq++
			// Auto-revert chaos back to healthy after 25s so the demo recovers cleanly.
			until := c.chaosUntil.Load()
			if until > 0 && time.Now().UnixNano() > until {
				c.chaosUntil.Store(0)
				c.mesh.SetScenario(testbed.ScenarioHealthy)
			}
			sc := c.mesh.Scenario()
			includeAI := (seq%5 == 0) || (sc == testbed.ScenarioGenAIPrefill)
			c.mesh.EmitTrace(context.Background(), rng, includeAI)
		}
	}
}

// SetScenario activates a fault scenario for 25 seconds (or healthy immediately).
func (c *Controller) SetScenario(sc testbed.FaultScenario) {
	c.mesh.SetScenario(sc)
	if sc == testbed.ScenarioHealthy {
		c.chaosUntil.Store(0)
	} else {
		c.chaosUntil.Store(time.Now().Add(25 * time.Second).UnixNano())
	}
}

// Scenario returns the active fault scenario.
func (c *Controller) Scenario() testbed.FaultScenario {
	return c.mesh.Scenario()
}

// TriggerFlood fires a 5-second 10x burst (~1,000 spans/sec) through the real OTLP receiver.
func (c *Controller) TriggerFlood() bool {
	if !c.floodActive.CompareAndSwap(false, true) {
		return false
	}
	go func() {
		defer c.floodActive.Store(false)
		rng := rand.New(rand.NewSource(time.Now().UnixNano()))
		stopAt := time.Now().Add(5 * time.Second)
		ticker := time.NewTicker(6 * time.Millisecond) // ~165 traces/s ≈ 1100 spans/s
		defer ticker.Stop()
		var i int
		for time.Now().Before(stopAt) {
			select {
			case <-c.stopCh:
				return
			case <-ticker.C:
				i++
				c.mesh.EmitTrace(context.Background(), rng, i%8 == 0)
			}
		}
	}()
	return true
}

// ReadOnly returns whether DEMO_READONLY is enabled.
func (c *Controller) ReadOnly() bool { return c.readOnly }

// ChaosLimiter returns the per-IP chaos rate limiter.
func (c *Controller) ChaosLimiter() *RateLimiter { return c.chaosLimiter }

// FloodLimiter returns the per-IP flood rate limiter.
func (c *Controller) FloodLimiter() *RateLimiter { return c.floodLimiter }

// ResetLimiter returns the per-IP reset rate limiter.
func (c *Controller) ResetLimiter() *RateLimiter { return c.resetLimiter }

// ValidResetToken checks if a request carries the configured DEMO_RESET_TOKEN.
func (c *Controller) ValidResetToken(r *http.Request) bool {
	if c.resetToken == "" {
		return false
	}
	if tok := r.Header.Get("X-Demo-Reset-Token"); tok == c.resetToken {
		return true
	}
	auth := r.Header.Get("Authorization")
	return strings.TrimPrefix(auth, "Bearer ") == c.resetToken && strings.HasPrefix(auth, "Bearer ")
}

// BackgroundSpansPerSec returns the configured background span rate.
func (c *Controller) BackgroundSpansPerSec() int { return c.bgSpansPS }

// Close stops the demo mesh simulator and flushes OTel providers.
func (c *Controller) Close() {
	close(c.stopCh)
	<-c.doneCh
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c.mesh.FlushAndClose(ctx)
	log.Printf("demo mesh controller stopped")
}
