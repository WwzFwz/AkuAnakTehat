#!/bin/sh
# Runs one Tester Agent practice scenario and keeps its evidence: the pods before and
# after, the agent's output, and its logs during the run.
#   sh scripts/gameday/practice.sh <scenario> <output-dir>
#   sh scripts/gameday/practice.sh kill-store docs/evidence/m2-2026-11-14/practice
# List the scenarios with: kubectl exec -n tester-agent daemonset/tester-agent -- /app list
set -eu

scenario="${1:?usage: practice.sh <scenario> <output-dir>}"
output="${2:?usage: practice.sh <scenario> <output-dir>}"
namespace="${KUBE_NAMESPACE:-sistem-informasi-kebencanaan-bnpb}"

case "$scenario" in
  *[!a-z0-9-]*) echo "scenario names are lowercase words joined by -" >&2; exit 1 ;;
esac

dir="$output/$scenario-$(date -u +%Y%m%dT%H%M%SZ)"
mkdir -p "$dir"
started=$(date -u +%Y-%m-%dT%H:%M:%SZ)

kubectl -n "$namespace" get pods -o wide > "$dir/pods-before.txt"
kubectl get nodes -o wide > "$dir/nodes-before.txt"
status=0
kubectl exec -n tester-agent daemonset/tester-agent -- /app run practice "$scenario" > "$dir/run.txt" 2>&1 || status=$?
kubectl logs -n tester-agent -l app=tester-agent --since-time="$started" --prefix > "$dir/tester-agent.log" 2>&1 || true
kubectl -n "$namespace" get pods -o wide > "$dir/pods-after.txt"
kubectl get nodes -o wide > "$dir/nodes-after.txt"

echo "scenario $scenario exited $status; evidence in $dir"
exit "$status"
