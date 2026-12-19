#!/usr/bin/env bash
set -euo pipefail

# Ephemeral ClickHouse data directory wiped on every container boot
rm -rf /var/lib/clickhouse/*
mkdir -p /var/lib/clickhouse /var/log/clickhouse-server /var/run/clickhouse-server /etc/clickhouse-server/users.d
chown -R clickhouse:clickhouse /var/lib/clickhouse /var/log/clickhouse-server /var/run/clickhouse-server

CH_USER="${CLICKHOUSE_USER:-demo}"
CH_PASS="${CLICKHOUSE_PASSWORD:-}"
if [[ -z "${CH_PASS}" ]]; then
  echo "ERROR: CLICKHOUSE_PASSWORD must be set in DEMO_MODE (no default fallback password)." >&2
  exit 1
fi

cat > /etc/clickhouse-server/users.d/demo-user.xml <<EOF
<clickhouse>
  <users>
    <default>
      <password></password>
      <networks>
        <ip>127.0.0.1</ip>
      </networks>
    </default>
    <${CH_USER}>
      <password>${CH_PASS}</password>
      <networks>
        <ip>127.0.0.1</ip>
      </networks>
      <profile>default</profile>
      <quota>default</quota>
      <access_management>1</access_management>
    </${CH_USER}>
  </users>
  <profiles>
    <default>
      <max_memory_usage>67108864</max_memory_usage>
      <max_threads>2</max_threads>
    </default>
  </profiles>
</clickhouse>
EOF

CH_PID=""
GO_PID=""

shutdown_all() {
  trap - TERM INT
  if [[ -n "${GO_PID}" ]] && kill -0 "${GO_PID}" 2>/dev/null; then
    kill -TERM "${GO_PID}" 2>/dev/null || true
  fi
  if [[ -n "${CH_PID}" ]] && kill -0 "${CH_PID}" 2>/dev/null; then
    kill -TERM "${CH_PID}" 2>/dev/null || true
  fi
  wait || true
}
trap 'shutdown_all; exit 0' TERM INT

echo "Boot diagnostics: id=$(id) arch=$(uname -m)" >&2
free -m >&2 || true

# Start ClickHouse OSS bound to localhost only as clickhouse user
# Log directly to console (stdout/stderr) so Render captures every startup error.
su -s /bin/sh clickhouse -c "exec clickhouse-server --config-file=/etc/clickhouse-server/config.xml -- --logger.console=1 --logger.level=warning" &
CH_PID=$!

# Wait for ClickHouse SELECT 1 readiness (fail fast if CH exits; allow 60s on 0.1 CPU)
for i in $(seq 1 60); do
  if ! kill -0 "${CH_PID}" 2>/dev/null; then
    set +e
    wait "${CH_PID}"
    CH_RC=$?
    set -e
    echo "ClickHouse OSS exited during startup (exit_code=${CH_RC})." >&2
    tail -n 40 /var/log/clickhouse-server/clickhouse-server.err.log >&2 2>/dev/null || true
    exit 1
  fi
  if clickhouse-client --host 127.0.0.1 --port 9000 --user "${CH_USER}" --password "${CH_PASS}" -q "SELECT 1" >/dev/null 2>&1; then
    break
  fi
  if [[ "$i" -eq 60 ]]; then
    echo "ClickHouse OSS failed to become ready within 60s." >&2
    tail -n 40 /var/log/clickhouse-server/clickhouse-server.err.log >&2 2>/dev/null || true
    shutdown_all
    exit 1
  fi
  sleep 1
done

# Start TracePulse Go engine in background so wait -n supervises both processes
/usr/local/bin/tracepulse \
  --storage=clickhouse \
  --clickhouse-addr="127.0.0.1:${CLICKHOUSE_PORT:-9000}" \
  --clickhouse-db="${CLICKHOUSE_DB:-tracepulse_demo}" \
  --clickhouse-user="${CH_USER}" \
  --clickhouse-password="${CH_PASS}" \
  --api-addr=":${PORT:-8080}" \
  --max-buffer-mb=64 \
  --gomemlimit-mb=160 \
  --assembly-window=5s \
  --root-grace=500ms &
GO_PID=$!

# All-or-nothing supervision: if EITHER ClickHouse or Go exits, tear down the other and fail
set +e
wait -n "${CH_PID}" "${GO_PID}"
EXIT_CODE=$?
set -e

echo "Supervised process exited (code=${EXIT_CODE}); tearing down container so orchestrator restarts." >&2
shutdown_all
exit "${EXIT_CODE:-1}"
