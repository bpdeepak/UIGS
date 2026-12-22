#!/usr/bin/env bash
# Resets the demo account to data/samples, then waits until the graph shows it.
# Run nightly by .github/workflows/demo-reset.yml; it doubles as the free-tier keep-alive,
# since it touches Postgres, CloudAMQP, Neo4j and Redis on every run.
#
# Usage: INGEST_URL=... GRAPH_URL=... INTERNAL_HMAC_SECRET=... scripts/demo-reset.sh
set -euo pipefail

: "${INGEST_URL:?set INGEST_URL}" "${GRAPH_URL:?set GRAPH_URL}" "${INTERNAL_HMAC_SECRET:?set INTERNAL_HMAC_SECRET}"
cd "$(dirname "$0")/.."

reset_path=/internal/v1/demo/reset
body=$(jq -cs '{credentials: .}' data/samples/*.json)
expected=$(jq -s length data/samples/*.json)

# Polls a URL until it answers 200 or the deadline passes. On failure it prints the last
# response, so the log names what is not ready: 502 means the instance is still booting,
# 503 means a dependency, and graph-engine says which one in the body.
wait_until() {
  local deadline=$((SECONDS + $1)) what=$2 url=$3 response code
  while :; do
    response=$(curl -s -w '\n%{http_code}' --max-time 60 "$url" || true)
    code=${response##*$'\n'}
    if [ "$code" = 200 ]; then
      return 0
    fi
    if [ $SECONDS -ge $deadline ]; then
      echo "timed out waiting for $what" >&2
      echo "last response: HTTP ${code:-none} $(printf '%s' "${response%$'\n'*}" | tr '\n' ' ' | cut -c1-300)" >&2
      return 1
    fi
    sleep 5
  done
}

echo "Waking graph-engine in the background (a free instance sleeps after 15 idle minutes)..."
curl -s -o /dev/null --max-time 120 "$GRAPH_URL/health" &

# A sleeping free instance answers 502 until it has booted, and ingestion migrates on
# startup, so wait for it: the retries below cannot outlast a cold start.
echo "Waiting for ingestion to be ready (Postgres and the broker reachable)..."
wait_until 600 "ingestion /ready" "$INGEST_URL/ready"

# Signed here, after the wait: pkg/auth allows 5 minutes of skew (maxSkew), so a timestamp
# taken before a slow boot would arrive expired. Python reads the secret from the env, not argv.
ts=$(date +%s)
sig=$(BODY="$body" TS="$ts" REQ_PATH="$reset_path" python3 -c '
import hashlib, hmac, os
msg = "\n".join([os.environ["TS"], "POST", os.environ["REQ_PATH"],
                 hashlib.sha256(os.environ["BODY"].encode()).hexdigest()])
print(hmac.new(os.environ["INTERNAL_HMAC_SECRET"].encode(), msg.encode(), hashlib.sha256).hexdigest())')

echo "Posting the reset..."
status=$(curl -s -o /dev/stderr -w '%{http_code}' --max-time 150 \
  --retry 4 --retry-delay 10 --retry-all-errors \
  -X POST "$INGEST_URL$reset_path" \
  -H 'Content-Type: application/json' -H "X-UIGS-Timestamp: $ts" -H "X-UIGS-Signature: $sig" \
  --data-binary "$body")
echo
if [ "$status" != 201 ]; then
  echo "reset failed: HTTP $status" >&2
  exit 1
fi

echo "Waiting for graph-engine to be ready (Neo4j and the broker reachable)..."
wait_until 600 "graph-engine /ready" "$GRAPH_URL/ready"

token=$(curl -sf --max-time 120 -X POST "$INGEST_URL/api/v1/auth/demo" | jq -r .access_token)
credentials() {
  curl -sf --max-time 60 -X POST "$GRAPH_URL/graphql" \
    -H 'Content-Type: application/json' -H "Authorization: Bearer $token" \
    -d '{"query":"{ identityGraph { nodes { nodeType } } }"}' |
    jq '[.data.identityGraph.nodes[] | select(.nodeType == "Credential")] | length'
}
echo "Waiting for the demo graph to show $expected credentials..."
deadline=$((SECONDS + 180))
until [ "$(credentials)" = "$expected" ]; do
  if [ $SECONDS -ge $deadline ]; then
    echo "timed out waiting for the demo graph (last count: $(credentials), want $expected)" >&2
    exit 1
  fi
  sleep 5
done
echo "Demo reset done: $expected credentials."
