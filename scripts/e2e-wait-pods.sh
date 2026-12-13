#!/usr/bin/env bash
#
# Wait until every pod in the tensorleap namespace is Running or Succeeded.
#
# Usage: scripts/e2e-wait-pods.sh <installer-or-leap-binary> [timeout-seconds]
#   scripts/e2e-wait-pods.sh ./tl
#   scripts/e2e-wait-pods.sh "leap server" 900
set -uo pipefail

TL="${1:?usage: e2e-wait-pods.sh <installer-binary> [timeout-seconds]}"
TIMEOUT="${2:-900}"
ELAPSED=0
while [ "$ELAPSED" -lt "$TIMEOUT" ]; do
  PHASES="$($TL tools kubectl get pods -n tensorleap --no-headers \
    -o custom-columns=NAME:.metadata.name,PHASE:.status.phase 2>/dev/null)"
  if [ -n "$PHASES" ] && ! echo "$PHASES" | awk '$2 != "Running" && $2 != "Succeeded"' | grep -q .; then
    echo "✅ All pods in tensorleap are up"
    exit 0
  fi
  sleep 10
  ELAPSED=$((ELAPSED + 10))
done
echo "❌ Timeout: not every pod in tensorleap is up"
$TL tools kubectl get pods -n tensorleap
exit 1
