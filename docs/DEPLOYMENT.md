# TracePulse Deployment Guide

## 1. Local Standalone Mode (Zero External Dependencies)
```bash
go run ./cmd/tracepulse \
  --storage=memory \
  --max-buffer-mb=128 \
  --gomemlimit-mb=220 \
  --assembly-window=5s
```
Open the Live Web Explorer at `http://localhost:8080`, Prometheus metrics at `http://localhost:8080/metrics`, and OTLP gRPC/HTTP on `:4317` / `:4318`.

## 2. Docker Compose (ClickHouse + TracePulse + 8-Service Testbed + Prometheus)
```bash
docker compose -f deploy/docker/docker-compose.yml up -d --build
```
Trigger scripted fault scenarios against the live testbed controller (`:9091`):
```bash
curl -X POST "http://localhost:9091/fault?scenario=db_latency_spike"
curl -X POST "http://localhost:9091/fault?scenario=genai_prefill_stall"
curl -X POST "http://localhost:9091/fault?scenario=healthy"
```

## 3. Kubernetes Deployment (`deploy/k8s/`)
Manifests include `Namespace`, `ConfigMap` (with Prometheus alert rules), `StatefulSet` (ClickHouse), `Deployment` (`tracepulse` with strict `limits.memory: 256Mi`, `GOMEMLIMIT_MB=220`, `/healthz` & `/readyz` probes), `Service`, and `HorizontalPodAutoscaler`.

```bash
kubectl kustomize deploy/k8s
kubectl apply -k deploy/k8s
```

## 4. OpenTelemetry Astronomy Shop Integration
Point the Astronomy Shop `otel-collector` (or services directly) to TracePulse's OTLP/gRPC endpoint:
```yaml
exporters:
  otlp/tracepulse:
    endpoint: "tracepulse.tracepulse.svc.cluster.local:4317"
    tls:
      insecure: true
```
