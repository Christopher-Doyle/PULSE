#!/bin/sh
# Load benchmark (POSIX twin of benchmark.ps1): a fresh pulse-server on port
# 4322, 10 replayed agents at the default 5 s interval plus one real agent,
# with server and agent CPU and memory sampled. See docs/benchmark.md.
set -eu
DEVICES=${DEVICES:-10}
DURATION=${DURATION:-30m}
SPEED=${SPEED:-20}
PORT=${PORT:-4322}
cd "$(dirname "$0")/.."
EXE=""
[ "$(go env GOOS)" = windows ] && EXE=.exe
WORK=bin/benchmark
rm -rf "$WORK/data"
mkdir -p "$WORK/data"
go build -o "bin/loadgen$EXE" ./tools/loadgen
APP_PORT=$PORT DATA_DIR="$WORK/data" LOG_LEVEL=warn "bin/pulse-server$EXE" serve &
SERVER=$!
trap 'kill $SERVER 2>/dev/null || true' EXIT INT TERM
ORIGIN="http://127.0.0.1:$PORT"
i=0
until curl -fs -o /dev/null "$ORIGIN/health/ready"; do
	i=$((i + 1))
	[ $i -ge 60 ] && { echo "pulse-server did not become ready on $ORIGIN" >&2; exit 1; }
	sleep 0.5
done
"bin/loadgen$EXE" -server "$ORIGIN" -devices "$DEVICES" -duration "$DURATION" -speed "$SPEED" \
	-watch "server=$SERVER" -agent "bin/pulse-agent$EXE" -data "$WORK/data" -out "$WORK/result.json"
echo "Result written to $WORK/result.json"
