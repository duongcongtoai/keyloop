#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

PORT="${PORT:-18080}"
DATABASE_URL="${DATABASE_URL:-postgres://postgres:postgres@localhost:55432/keyloop?sslmode=disable}"
TMP="$(mktemp -d)"
SERVER_PID=""

cleanup() {
  local status=$?
  trap - EXIT INT TERM
  if [[ -n "$SERVER_PID" ]] && kill -0 "$SERVER_PID" 2>/dev/null; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  if [[ $status -ne 0 && -f "$TMP/server.log" ]]; then
    echo "--- server log ---" >&2
    tail -50 "$TMP/server.log" >&2
  fi
  rm -rf "$TMP"
  exit "$status"
}
trap cleanup EXIT INT TERM

echo "building server"
go build -o "$TMP/server" ./cmd/server

echo "starting server on 127.0.0.1:$PORT"
DATABASE_URL="$DATABASE_URL" PORT="$PORT" "$TMP/server" >"$TMP/server.log" 2>&1 &
SERVER_PID=$!

ready=0
for _ in $(seq 1 60); do
  if curl -fsS "http://127.0.0.1:$PORT/health" >/dev/null 2>&1; then
    ready=1
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    echo "server exited before becoming ready" >&2
    exit 1
  fi
  sleep 0.5
done
if [[ $ready -ne 1 ]]; then
  echo "server did not become ready on 127.0.0.1:$PORT" >&2
  exit 1
fi

SERVER_URL="http://127.0.0.1:$PORT" go run ./cmd/harness
