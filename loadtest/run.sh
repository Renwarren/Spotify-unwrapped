#!/usr/bin/env bash
# Cold, warm and pre-warmed runs of the launch load against ScyllaDB.
#
#   loadtest/run.sh [peak requests per second]
#
# Needs Docker, a published dataset (cmd/publish) and the ScyllaDB container up.
# "Cold" restarts ScyllaDB and drops the page cache of Docker's VM, so the first
# reads come from disk. The server is restarted too, so no connection is warm.
set -euo pipefail
cd "$(dirname "$0")/.."

RATE=${1:-3000}
COMPOSE="docker compose -f docker/compose.yml"
OUT=data/loadtest
EXE=$OUT/serve
mkdir -p "$OUT"
go build -o "$EXE" ./cmd/serve
[ -f "$EXE.exe" ] && EXE="$EXE.exe"

k6() { MSYS_NO_PATHCONV=1 docker run --rm -v "$PWD/loadtest:/scripts" -v "$PWD/$OUT:/data" "$@"; }

stop_server() { pkill -f "$(basename "$EXE")" 2>/dev/null || taskkill //F //IM "$(basename "$EXE")" >/dev/null 2>&1 || true; }

start_server() {
  stop_server
  "$EXE" -addr :8080 > "$OUT/serve.log" 2>&1 &
  for _ in $(seq 1 30); do curl -sf localhost:8080/healthz >/dev/null && return; sleep 1; done
  echo "server did not start" >&2; exit 1
}

restart_cold() {
  stop_server
  $COMPOSE restart scylla >/dev/null
  until [ "$(docker inspect -f '{{.State.Health.Status}}' "$($COMPOSE ps -q scylla)")" = healthy ]; do sleep 2; done
  MSYS_NO_PATHCONV=1 docker run --rm --privileged alpine sh -c 'sync; echo 3 > /proc/sys/vm/drop_caches'
  start_server
}

run() { # name
  k6 -e RATE="$RATE" grafana/k6 run --quiet --summary-export "/data/summary-$1.json" /scripts/launch.js >/dev/null 2>&1 || true
  echo "finished $1"
}

echo "== cold: restarted database, empty caches"
restart_cold
run cold
echo "== warm: the same server straight after"
run warm
echo "== pre-warmed: restarted, then every report read once"
restart_cold
k6 grafana/k6 run --quiet /scripts/warm.js >/dev/null 2>&1
run prewarmed
stop_server
