.PHONY: build test test-race bench fault-eval load-pprof k8s-validate up down reproduce

build:
	go build ./...

test:
	go test -v ./...

test-race:
	go test -race -v ./...

bench:
	go test -bench=. -benchmem ./internal/ingest/...

fault-eval:
	go run ./benchmarks/fault_eval

load-pprof:
	mkdir -p benchmarks/results
	go build -gcflags="-m" ./internal/ingest ./internal/sampler 2> benchmarks/results/escape_analysis.txt || true
	go build -o /tmp/tracepulse ./cmd/tracepulse
	go build -o /tmp/loadgen ./cmd/loadgen
	/tmp/tracepulse --storage=memory --max-buffer-mb=128 --gomemlimit-mb=220 --assembly-window=2s --workers=8 & \
		TP_PID=$$!; \
		sleep 2; \
		/tmp/loadgen --sps=55000 --duration=8s --workers=8 --batch-spans=100 --capture-pprof-dir=benchmarks/results --out=benchmarks/results/load_50k.json; \
		/tmp/loadgen --sps=120000 --duration=4s --workers=12 --batch-spans=200 --out=benchmarks/results/load_burst.json; \
		kill $$TP_PID || true
	go tool pprof -top -nodecount=15 benchmarks/results/cpu.pprof > benchmarks/results/cpu_top.txt
	go tool pprof -top -nodecount=15 benchmarks/results/heap.pprof > benchmarks/results/heap_top.txt
	rm -f /tmp/tracepulse /tmp/loadgen

k8s-validate:
	kubectl kustomize deploy/k8s > /dev/null && kubectl apply --dry-run=client --validate=false -k deploy/k8s

up:
	docker compose -f deploy/docker/docker-compose.yml up -d --build

down:
	docker compose -f deploy/docker/docker-compose.yml down -v

reproduce: test-race bench fault-eval k8s-validate
