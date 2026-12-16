# TracePulse Live Demo Runbook (`DEMO.md`)

This runbook documents the **$0.00/mo** zero-credit-card deployment of the TracePulse live demo:

- **Backend**: Render Free Docker Web Service (`Dockerfile.demo`) running **TracePulse (Go 1.24)** + **open-source ClickHouse OSS (`clickhouse-server:24.8-alpine`)** in a single container, with ClickHouse bound strictly to `127.0.0.1:9000` (`max_server_memory_usage ≈ 205 MB`, `max_memory_usage = 64 MB`, `max_threads = 2`, ephemeral `/var/lib/clickhouse` wiped on boot).
- **Frontend**: Vercel Hobby (`frontend/` Next.js App Router) calling the Render Go API directly (`NEXT_PUBLIC_API_BASE_URL`).
- **Keep-Warm**: UptimeRobot Free (5-minute HTTP monitor on `/readyz`, which executes `SELECT 1` against ClickHouse OSS).
- **Hourly Reset**: cron-job.org Free (`POST /demo/reset` with `DEMO_RESET_TOKEN`).

> **Note**: No LLM is used anywhere in this demo. GenAI (`gen_ai.*`) spans are emitted by the deterministic mesh simulator and parsed natively by TracePulse's Go engine; no external LLM API keys are involved.

---

## 1. Local Docker 512 MB Preflight

```bash
docker build -f Dockerfile.demo -t tracepulse-demo .
docker run --rm --memory=512m --cpus=0.5 -p 8080:8080 \
  -e DEMO_MODE=true \
  -e DEMO_RESET_TOKEN=local_dev_token \
  -e CLICKHOUSE_PASSWORD=local_ch_pass \
  tracepulse-demo
```

Verify locally:
- `curl http://localhost:8080/healthz` -> `{"status":"ok","mode":"demo","mesh":"simulated","storage":"clickhouse-oss","spans_background_per_sec":100}`
- `curl http://localhost:8080/readyz` -> `{"status":"ok"}` (executes `SELECT 1` on local ClickHouse OSS)

---

## 2. Render Free Docker Deployment

1. Create a **New Web Service** on Render (Free plan, **$0/mo**, no credit card).
2. Connect `Chiranth-D-Nandi/opentelemetry-tail-sampler-rca` (`main` branch).
3. Set **Dockerfile Path**: `Dockerfile.demo`.
4. Set **Health Check Path**: `/readyz`.
5. Configure environment variables:
   - `DEMO_MODE=true`
   - `DEMO_READONLY=false` (set `true` as an instant kill switch to disable `/demo/chaos` and `/demo/flood` while keeping the live feed running)
   - `DEMO_RESET_TOKEN=<random-32-byte-hex>`
   - `BACKGROUND_SPANS_PER_SEC=100`
   - `PORT=8080`
   - `CLICKHOUSE_HOST=127.0.0.1`
   - `CLICKHOUSE_PORT=9000`
   - `CLICKHOUSE_DB=tracepulse_demo`
   - `CLICKHOUSE_USER=demo`
   - `CLICKHOUSE_PASSWORD=<random-password>`

> Render's free tier spins down after ~15 minutes of inactivity (~30–60s cold start). The UptimeRobot 5-minute keep-warm ping below is **required** so reviewers do not hit cold starts.

---

## 3. Vercel Hobby Frontend Deployment

1. Import `Chiranth-D-Nandi/opentelemetry-tail-sampler-rca` on Vercel (Hobby plan, **$0/mo**).
2. Set **Root Directory** to `frontend`.
3. Add environment variable: `NEXT_PUBLIC_API_BASE_URL=https://<your-render-service>.onrender.com`.
4. Deploy and verify OG card (`/og.svg`) and favicon (`/favicon.svg`).

---

## 4. UptimeRobot & cron-job.org Setup

- **UptimeRobot (Free)**: Create an HTTP(S) monitor on `https://<your-render-service>.onrender.com/readyz` every **5 minutes**, alerting after 2 consecutive failures.
- **cron-job.org (Free)**: Create an hourly cron job sending `POST https://<your-render-service>.onrender.com/demo/reset` with header `X-Demo-Reset-Token: <DEMO_RESET_TOKEN>` (expect HTTP `200`).

---

## 5. Cost Statement & Free-Tier Limits

| Service | Tier | Monthly Cost | Limits & At-Limit Behavior |
| :--- | :--- | :---: | :--- |
| Vercel | Hobby | **$0.00** | 100 GB bandwidth/mo; static/client UI |
| Render | Free Web Service | **$0.00** | 512 MB RAM, 750 free hrs/mo, 15-min idle spin-down |
| ClickHouse OSS | Self-hosted in Render container | **$0.00** | Localhost only, `max_server_memory_usage ≈ 205 MB` |
| UptimeRobot | Free | **$0.00** | 50 monitors, 5-min interval |
| cron-job.org | Free | **$0.00** | Hourly `POST /demo/reset` |
| **Total** | — | **$0.00 / mo** | — |

---

## 6. Environment Verification Status & Disclosures

- **Verified locally**:
  - `go test -race ./...`: **9 / 9** test packages passed (`internal/api`, `internal/demo`, `internal/genai`, `internal/ingest`, `internal/intern`, `internal/rca`, `internal/sampler`, `internal/stats`, `internal/storage`).
  - `frontend/` Next.js production build (`npm run build`) and live end-to-end integration against `DEMO_MODE=true` Go engine.
  - **Docker 512 MB + ClickHouse OSS `24.8.14.39` Preflight** (`docker run --memory=512m --cpus=0.5`):
    - `/readyz` (`SELECT 1`) & `/healthz` (`"storage":"clickhouse-oss"`) passed.
    - `SHOW TABLES` verified `tracepulse_spans`, `tracepulse_red_1m`, `tracepulse_red_1m_mv`, `tracepulse_incidents`.
    - `POST /demo/chaos` (`db_latency_spike`) -> `#1 inventory-db:UPDATE inventory_stock` (`LATENCY_SPIKE`, `confidence_score: 0.783`, `self_time_delta_ms: 359.62`) within 5s.
    - `POST /demo/flood` & `system.parts` query passed with container RSS at **`91.14–93.40 MiB / 512 MiB` (`17.8%–18.2%`)** — zero OOM.
- **Not yet executed** (requires external Render, Vercel, UptimeRobot, and `cron-job.org` accounts):
  - Live Render URL, Vercel URL, UptimeRobot 24h streak, and hourly `cron-job.org` execution.
- **Blocked on billing**: None ($0.00/mo, zero card-requiring services).
