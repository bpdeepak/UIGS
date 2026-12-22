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

# Same scheme as pkg/auth: HMAC-SHA256 over "ts\nPOST\npath\nsha256hex(body)". Python reads
# the secret from the environment, so it never appears in a process list.
ts=$(date +%s)
sig=$(BODY="$body" TS="$ts" REQ_PATH="$reset_path" python3 -c '
import hashlib, hmac, os
msg = "\n".join([os.environ["TS"], "POST", os.environ["REQ_PATH"],
                 hashlib.sha256(os.environ["BODY"].encode()).hexdigest()])
print(hmac.new(os.environ["INTERNAL_HMAC_SECRET"].encode(), msg.encode(), hashlib.sha256).hexdigest())')

# Polls until "$@" succeeds or the deadline passes.
wait_until() {
  local deadline=$((SECONDS + $1)) what=$2
  shift 2
  until "$@"; do
    if [ $SECONDS -ge $deadline ]; then
      echo "timed out waiting for $what" >&2
      return 1
    fi
    sleep 5
  done
}

echo "Waking both services in the background (a free instance sleeps after 15 idle minutes)..."
curl -s -o /dev/null --max-time 120 "$GRAPH_URL/health" &
curl -s -o /dev/null --max-time 120 "$INGEST_URL/health" &

# Booting outlasts the retries below: Render answers 502 until the process is up, and
# ingestion runs its migrations on startup. Wait for it, so the POST that follows is
# the one that gets through, rather than the last of a doomed handful. Without this the
# nightly run failed on a cold instance, ~40 s of 502s and no reset.
echo "Waiting for ingestion to be ready (Postgres and the broker reachable)..."
wait_until 300 "ingestion /ready" curl -sf -o /dev/null --max-time 60 "$INGEST_URL/ready"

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
wait_until 300 "graph-engine /ready" curl -sf -o /dev/null --max-time 60 "$GRAPH_URL/ready"

token=$(curl -sf --max-time 120 -X POST "$INGEST_URL/api/v1/auth/demo" | jq -r .access_token)
credentials() {
  curl -sf --max-time 60 -X POST "$GRAPH_URL/graphql" \
    -H 'Content-Type: application/json' -H "Authorization: Bearer $token" \
    -d '{"query":"{ identityGraph { nodes { nodeType } } }"}' |
    jq '[.data.identityGraph.nodes[] | select(.nodeType == "Credential")] | length'
}
has_expected() { [ "$(credentials)" = "$expected" ]; }

echo "Waiting for the demo graph to show $expected credentials..."
wait_until 180 "the demo graph" has_expected
echo "Demo reset done: $expected credentials."
