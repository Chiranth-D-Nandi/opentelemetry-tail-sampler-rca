package main

import (
	"context"
	"flag"
	"log"
	"net"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/tracepulse/tracepulse/internal/api"
	"github.com/tracepulse/tracepulse/internal/demo"
	"github.com/tracepulse/tracepulse/internal/ingest"
	"github.com/tracepulse/tracepulse/internal/intern"
	"github.com/tracepulse/tracepulse/internal/model"
	"github.com/tracepulse/tracepulse/internal/rca"
	"github.com/tracepulse/tracepulse/internal/sampler"
	"github.com/tracepulse/tracepulse/internal/stats"
	"github.com/tracepulse/tracepulse/internal/storage"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
)

func main() {
	var (
		grpcAddr       = flag.String("grpc-addr", ":4317", "OTLP gRPC listen address")
		httpOTLPAddr   = flag.String("http-otlp-addr", ":4318", "OTLP HTTP listen address")
		apiAddr        = flag.String("api-addr", ":8080", "Query API & Web Explorer listen address")
		pprofAddr      = flag.String("pprof-addr", ":6060", "pprof listen address (empty to disable)")
		maxBufferMB    = flag.Int("max-buffer-mb", 128, "Hard trace assembly buffer ceiling in MB")
		ringCap        = flag.Int("ring-capacity", 65536, "Bounded ingestion ring buffer span capacity")
		backpressure   = flag.String("backpressure", "shed_healthy_first", "Backpressure policy: shed_healthy_first|drop_newest|block")
		assemblyWindow = flag.Duration("assembly-window", 5*time.Second, "Trace assembly wait window")
		rootGrace      = flag.Duration("root-grace", 500*time.Millisecond, "Early flush grace period after root span arrives")
		rcaWindow      = flag.Duration("rca-window", 60*time.Second, "Sliding window for RCA incident aggregation")
		workers        = flag.Int("workers", 4, "Number of ingestion/assembly workers")
		storageMode    = flag.String("storage", "memory", "Storage backend: clickhouse|memory")
		chAddr         = flag.String("clickhouse-addr", envOr("CLICKHOUSE_ADDR", "localhost:9000"), "ClickHouse native address")
		chDB           = flag.String("clickhouse-db", envOr("CLICKHOUSE_DB", "default"), "ClickHouse database")
		chUser         = flag.String("clickhouse-user", envOr("CLICKHOUSE_USER", "default"), "ClickHouse user")
		chPass         = flag.String("clickhouse-password", envOr("CLICKHOUSE_PASSWORD", ""), "ClickHouse password")
		softMemMB      = flag.Int64("gomemlimit-mb", 220, "Go runtime soft memory limit in MiB")
	)
	flag.Parse()

	demoMode := os.Getenv("DEMO_MODE") == "true"
	if demoMode {
		if port := os.Getenv("PORT"); port != "" {
			*apiAddr = ":" + port
		}
		if chHost := os.Getenv("CLICKHOUSE_HOST"); chHost != "" {
			chPort := envOr("CLICKHOUSE_PORT", "9000")
			*chAddr = net.JoinHostPort(chHost, chPort)
		}
		if *storageMode == "memory" && os.Getenv("CLICKHOUSE_HOST") != "" {
			*storageMode = "clickhouse"
		}
		// Keep single-node 512MB container well within RSS budget alongside ClickHouse OSS.
		if *maxBufferMB > 64 {
			*maxBufferMB = 64
		}
		if *softMemMB > 160 {
			*softMemMB = 160
		}
	}

	if *softMemMB > 0 {
		debug.SetMemoryLimit(*softMemMB * 1024 * 1024)
	}

	var policy ingest.BackpressurePolicy
	switch *backpressure {
	case "drop_newest":
		policy = ingest.PolicyDropNewest
	case "block":
		policy = ingest.PolicyBlockWithTimeout
	default:
		policy = ingest.PolicyShedHealthyFirst
	}

	reg := prometheus.NewRegistry()
	reg.MustRegister(prometheus.NewGoCollector(), prometheus.NewProcessCollector(prometheus.ProcessCollectorOpts{}))

	tbl := intern.NewTable()
	ring := ingest.NewRingBuffer(*ringCap, policy, 10*time.Millisecond)
	ingestMetrics := ingest.NewMetrics(reg)
	otlpRecv := ingest.NewOTLPReceiver(tbl, ring, ingestMetrics)

	tracker := stats.NewTracker()
	rcaAgg := rca.NewIncidentAggregator(*rcaWindow, tbl, tracker)
	traceBuf := sampler.NewTraceBuffer(int64(*maxBufferMB)*1024*1024, *assemblyWindow, *rootGrace)
	smp := sampler.NewSampler(sampler.DefaultConfig(), tbl, tracker, rcaAgg, reg)

	var store storage.Store
	if *storageMode == "clickhouse" {
		var chStore *storage.ClickHouseStore
		var err error
		for attempt := 1; attempt <= 15; attempt++ {
			chStore, err = storage.NewClickHouseStore(*chAddr, *chDB, *chUser, *chPass, 2000, time.Second)
			if err == nil {
				break
			}
			log.Printf("ClickHouse connect attempt %d/15 failed: %v (retrying in 2s)", attempt, err)
			time.Sleep(2 * time.Second)
		}
		if err != nil {
			log.Fatalf("failed to initialize ClickHouse store: %v", err)
		}
		store = chStore
		log.Printf("TracePulse connected to ClickHouse at %s", *chAddr)
	} else {
		store = storage.NewMemoryStore(10000)
		log.Printf("TracePulse using bounded MemoryStore")
	}

	// Start ingestion workers draining RingBuffer -> TraceBuffer.
	ingestStop := make(chan struct{})
	var workerWG sync.WaitGroup
	for i := 0; i < *workers; i++ {
		workerWG.Add(1)
		go func() {
			defer workerWG.Done()
			for {
				sp, ok := ring.Pop(ingestStop)
				if !ok {
					return
				}
				traceBuf.Add(sp, time.Now())
			}
		}()
	}

	// Start tail-sampling & RCA flush loop.
	flushStop := make(chan struct{})
	var flushWG sync.WaitGroup
	flushWG.Add(1)
	go func() {
		defer flushWG.Done()
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case now := <-ticker.C:
				drainAndEvaluate(traceBuf, smp, store, now, false)
			case <-flushStop:
				return
			}
		}
	}()

	// Start OTLP gRPC server.
	grpcLis, err := net.Listen("tcp", *grpcAddr)
	if err != nil {
		log.Fatalf("grpc listen %s: %v", *grpcAddr, err)
	}
	grpcSrv := grpc.NewServer()
	coltracepb.RegisterTraceServiceServer(grpcSrv, otlpRecv)
	go func() {
		log.Printf("OTLP gRPC receiver listening on %s", *grpcAddr)
		if err := grpcSrv.Serve(grpcLis); err != nil {
			log.Printf("grpc server stopped: %v", err)
		}
	}()

	// Start OTLP HTTP server.
	otlpMux := http.NewServeMux()
	otlpMux.Handle("/v1/traces", otlpRecv)
	otlpHTTPSrv := &http.Server{Addr: *httpOTLPAddr, Handler: otlpMux}
	go func() {
		log.Printf("OTLP HTTP receiver listening on %s", *httpOTLPAddr)
		if err := otlpHTTPSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("otlp http server stopped: %v", err)
		}
	}()

	// Start Query API & Web Explorer.
	apiSrv := api.NewServer(store, ring, traceBuf, smp, rcaAgg, reg)
	var demoCtrl *demo.Controller
	if demoMode {
		bgSPS := 100
		if v := os.Getenv("BACKGROUND_SPANS_PER_SEC"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				bgSPS = n
			}
		}
		// Default public demo to read-only; require explicit DEMO_READONLY=false opt-in.
		readOnly := os.Getenv("DEMO_READONLY") != "false"
		resetToken := os.Getenv("DEMO_RESET_TOKEN")
		var err error
		demoCtrl, err = demo.NewController(context.Background(), "127.0.0.1"+*grpcAddr, bgSPS, readOnly, resetToken)
		if err != nil {
			log.Fatalf("failed to start demo mesh controller: %v", err)
		}
		apiSrv.SetDemoController(demoCtrl)
		log.Printf("DEMO_MODE enabled (bg_sps=%d, readonly=%v)", bgSPS, readOnly)
	}
	httpAPISrv := &http.Server{Addr: *apiAddr, Handler: apiSrv}
	go func() {
		log.Printf("Query API & Web Explorer listening on %s", *apiAddr)
		if err := httpAPISrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("api server stopped: %v", err)
		}
	}()

	if *pprofAddr != "" {
		go func() {
			log.Printf("pprof listening on %s", *pprofAddr)
			_ = http.ListenAndServe(*pprofAddr, nil)
		}()
	}

	// Wait for SIGINT/SIGTERM and execute graceful drain.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	sig := <-sigCh
	log.Printf("received %s, draining in-flight traces...", sig)

	shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if demoCtrl != nil {
		demoCtrl.Close()
	}
	grpcSrv.GracefulStop()
	_ = otlpHTTPSrv.Shutdown(shutCtx)
	_ = httpAPISrv.Shutdown(shutCtx)

	close(ingestStop)
	workerWG.Wait()

	close(flushStop)
	flushWG.Wait()

	// Final drain of all remaining traces in TraceBuffer so zero traces are lost.
	drainAndEvaluate(traceBuf, smp, store, time.Now(), true)

	if err := store.Flush(shutCtx); err != nil {
		log.Printf("final store flush error: %v", err)
	}
	if err := store.Close(); err != nil {
		log.Printf("store close error: %v", err)
	}
	log.Printf("TracePulse shutdown complete.")
}

func drainAndEvaluate(tb *sampler.TraceBuffer, smp *sampler.Sampler, store storage.Store, now time.Time, forceAll bool) {
	ready := tb.DrainReady(now, forceAll)
	for _, entry := range ready {
		_, records, _ := smp.EvaluateTrace(entry, now)
		if len(records) > 0 {
			store.EnqueueSpans(records)
			edges := storage.ExtractTopologyEdges(records)
			if len(edges) > 0 {
				store.RecordTopologyEdges(edges)
			}
		}
		for _, sp := range entry.Spans {
			model.ReleaseSpan(sp)
		}
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
