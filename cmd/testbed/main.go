package main

import (
	"context"
	"flag"
	"log"
	"math/rand"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tracepulse/tracepulse/testbed"
)

func main() {
	var (
		otlpEndpoint = flag.String("otlp-endpoint", "localhost:4317", "TracePulse OTLP gRPC endpoint")
		ctrlAddr     = flag.String("ctrl-addr", ":9091", "Fault-injection HTTP control address")
		rps          = flag.Int("rps", 20, "Traces per second to generate")
		scenario     = flag.String("scenario", "healthy", "Initial fault scenario")
	)
	flag.Parse()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	mesh, err := testbed.NewMesh(ctx, *otlpEndpoint)
	if err != nil {
		log.Fatalf("init testbed mesh: %v", err)
	}
	defer mesh.FlushAndClose(context.Background())

	mesh.SetScenario(testbed.FaultScenario(*scenario))

	mux := http.NewServeMux()
	mux.HandleFunc("/fault", func(w http.ResponseWriter, r *http.Request) {
		sc := r.URL.Query().Get("scenario")
		if sc == "" {
			sc = "healthy"
		}
		mesh.SetScenario(testbed.FaultScenario(sc))
		_, _ = w.Write([]byte("scenario=" + sc + "\n"))
	})
	srv := &http.Server{Addr: *ctrlAddr, Handler: mux}
	go func() {
		log.Printf("Testbed fault controller on %s (target=%s, scenario=%s)", *ctrlAddr, *otlpEndpoint, *scenario)
		_ = srv.ListenAndServe()
	}()

	rng := rand.New(rand.NewSource(42))
	interval := time.Second / time.Duration(*rps)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	var i int
	for {
		select {
		case <-ctx.Done():
			_ = srv.Shutdown(context.Background())
			return
		case <-ticker.C:
			i++
			mesh.EmitTrace(ctx, rng, i%5 == 0)
		}
	}
}
