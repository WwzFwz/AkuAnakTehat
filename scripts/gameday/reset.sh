#!/bin/sh
# Returns the cluster to the starting point of a practice or exam run. It reapplies
# every manifest and ConfigMap with deploy.sh, which also restores replica counts and
# environment changed during tests, then puts PVMBG Mock back to its normal schema.
#   sh scripts/gameday/reset.sh
# Stored data is kept. Clearing HazardEvents, raw topics, or fire-processor state for a
# fresh exam feed is a separate, deliberate step and is not done here.
set -eu

namespace="${KUBE_NAMESPACE:-sistem-informasi-kebencanaan-bnpb}"
root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
port=18082

kubectl -n "$namespace" scale deployment/aggregator --replicas=3
kubectl -n "$namespace" scale deployment/sensor-pantai --replicas=1
sh "$root/scripts/deploy/deploy.sh" demo

kubectl -n "$namespace" port-forward svc/pvmbg-mock "$port:8082" >/dev/null 2>&1 &
forward=$!
trap 'kill "$forward" 2>/dev/null || true' EXIT
for _ in 1 2 3 4 5 6 7 8 9 10; do
  if curl -s -o /dev/null "http://127.0.0.1:$port/health"; then break; fi
  sleep 1
done
for body in '{"mode":"none"}' '{"version":1}' '{"enabled":false}'; do
  path=/admin/schema-version
  [ "$body" = '{"enabled":false}' ] && path=/admin/outage
  curl -sf -X POST -H 'Content-Type: application/json' -d "$body" "http://127.0.0.1:$port$path" >/dev/null
done
echo "reset done: manifests reapplied, Aggregator 3 replicas, Sensor Pantai up, PVMBG normal"
