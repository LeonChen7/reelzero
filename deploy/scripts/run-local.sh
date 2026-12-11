#!/usr/bin/env bash
# Run all five backend services in one terminal with prefixed, colored logs.
# Ctrl-C stops everything.
#
# Usage (from the repository root):  bash deploy/scripts/run-local.sh
# Prerequisites:                     make infra-up && make migrate-up && make build-local
set -euo pipefail

if [[ ! -f Makefile || ! -d app/gateway ]]; then
  echo "run this from the repository root" >&2
  exit 1
fi
if [[ ! -x bin/gateway ]]; then
  echo "no binaries in bin/, run 'make build-local' first" >&2
  exit 1
fi

# Same defaults as LOCAL_ENV in the Makefile; already-exported variables win.
export ETCD_HOSTS="${ETCD_HOSTS:-127.0.0.1:2379}"
export MYSQL_HOST="${MYSQL_HOST:-127.0.0.1}"
export MYSQL_PORT="${MYSQL_PORT:-3309}"
export MYSQL_PASSWORD="${MYSQL_PASSWORD:-yourpassword}"
export REDIS_HOST="${REDIS_HOST:-127.0.0.1:6888}"
export KAFKA_BROKERS="${KAFKA_BROKERS:-127.0.0.1:9092}"
export ACCESS_SECRET="${ACCESS_SECRET:-local-dev-only-secret-do-not-deploy}"
export OTLP_ENDPOINT="${OTLP_ENDPOINT:-localhost:4317}"
export RATELIMIT_REDIS_HOST="${RATELIMIT_REDIS_HOST:-127.0.0.1:6888}"
export STORAGE_PROVIDER="${STORAGE_PROVIDER:-s3}"
export S3_ENDPOINT="${S3_ENDPOINT:-http://127.0.0.1:9000}"
export S3_ACCESS_KEY="${S3_ACCESS_KEY:-reelzero}"
export S3_SECRET_KEY="${S3_SECRET_KEY:-reelzero-secret}"
export S3_BUCKET="${S3_BUCKET:-reelzero}"
export S3_PUBLIC_BASE_URL="${S3_PUBLIC_BASE_URL:-http://localhost:9000/reelzero}"

cleanup() {
  trap - INT TERM EXIT
  echo
  echo "stopping all services..."
  # Signal the whole process group so no child process is left behind.
  kill 0 2>/dev/null || true
}
trap cleanup INT TERM EXIT

start() {
  local name=$1 color=$2 bin=$3 conf=$4
  local prefix
  prefix=$(printf '\033[%sm%-16s\033[0m' "$color" "$name")
  # Prefix each line in pure bash: sed/awk buffer output differently across platforms.
  ( "./bin/$bin" -f "$conf" 2>&1 | while IFS= read -r line; do printf '%s| %s\n' "$prefix" "$line"; done ) &
}

# RPC services first, gateway last (the gateway is non-blocking, so order only
# affects the first few seconds).
start user.rpc          32 user-rpc          app/user/rpc/etc/user.yaml
start video.rpc         33 video-rpc         app/video/rpc/etc/video.yaml
start interaction.rpc   35 interaction-rpc   app/interaction/rpc/etc/interaction.yaml
start comm.rpc          36 communication-rpc app/communication/rpc/etc/communication.yaml
sleep 1
start gateway           34 gateway           app/gateway/api/etc/tiktok-api.yaml

echo "all services started: gateway at http://localhost:8888 (Ctrl-C to stop)"
wait
