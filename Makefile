.PHONY: build test test-race bench fault-eval k8s-validate up down reproduce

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

k8s-validate:
	kubectl kustomize deploy/k8s > /dev/null && kubectl apply --dry-run=client -k deploy/k8s

up:
	docker compose -f deploy/docker/docker-compose.yml up -d --build

down:
	docker compose -f deploy/docker/docker-compose.yml down -v

reproduce: test-race bench fault-eval k8s-validate
