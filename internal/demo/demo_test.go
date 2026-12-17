package demo

import (
	"net/http"
	"testing"
)

func TestRateLimiterPerHour(t *testing.T) {
	rl := NewRateLimiter(3)
	for i := 0; i < 3; i++ {
		if !rl.Allow("1.2.3.4") {
			t.Fatalf("expected request %d to be allowed", i+1)
		}
	}
	if rl.Allow("1.2.3.4") {
		t.Fatalf("expected 4th request from same IP to be rate limited")
	}
	if !rl.Allow("5.6.7.8") {
		t.Fatalf("expected different IP to have independent quota")
	}
}

func TestClientIPExtraction(t *testing.T) {
	req, _ := http.NewRequest(http.MethodPost, "/demo/chaos", nil)
	req.RemoteAddr = "10.0.0.5:12345"
	req.Header.Set("X-Forwarded-For", "203.0.113.10, 10.0.0.5")

	// Without TRUSTED_PROXY=true, X-Forwarded-For must be ignored.
	t.Setenv("TRUSTED_PROXY", "")
	if got := ClientIP(req); got != "10.0.0.5" {
		t.Fatalf("got %q, want 10.0.0.5 when TRUSTED_PROXY is unset", got)
	}

	// With TRUSTED_PROXY=true, rightmost hop is used.
	t.Setenv("TRUSTED_PROXY", "true")
	if got := ClientIP(req); got != "10.0.0.5" {
		t.Fatalf("got %q, want 10.0.0.5", got)
	}
}
