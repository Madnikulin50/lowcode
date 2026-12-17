#!/usr/bin/env bash
# Load test: 100 events/sec for 5 minutes via logger, measures RSS and lag via /status.
set -euo pipefail

DURATION="${LOAD_DURATION_SEC:-300}"
RATE="${LOAD_RATE_PER_SEC:-100}"
AGENT_URL="${AGENT_STATUS_URL:-http://127.0.0.1:18091}"
MARKER="load-$(date +%s)"

echo "Starting load: ${RATE}/s for ${DURATION}s (marker=${MARKER})"
START=$(date +%s)
BATCH=10
SLEEP=$(python3 -c "print(${BATCH} / ${RATE})")

while (( $(date +%s) - START < DURATION )); do
  for ((i=0; i<BATCH; i++)); do
    logger "${MARKER}-$(date +%s%N)"
  done
  sleep "$SLEEP"
done

echo "Load generation finished. Agent status:"
curl -s "$AGENT_URL/status" | python3 -m json.tool
RSS_KB=$(ps -o rss= -C syslog-agent 2>/dev/null || docker stats --no-stream --format '{{.MemUsage}}' test14-syslog-agent-1)
echo "Agent RSS: ${RSS_KB}"
echo "Done. Verify p95 <=10s and report <=3s in UI / e2e_dashboard.mjs."
