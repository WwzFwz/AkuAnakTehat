#!/bin/sh
# Finds one correlation ID in the logs of every pod in the application namespace, so
# a failure can be explained from evidence (P5.7). Lines are printed with the pod name
# and sorted by their JSON time field.
#   sh scripts/gameday/find-correlation.sh <correlation-id> [since, default 1h]
# Logs of pods that were already deleted are gone and cannot be searched.
set -eu

id="${1:?usage: find-correlation.sh <correlation-id> [since]}"
since="${2:-1h}"
namespace="${KUBE_NAMESPACE:-sistem-informasi-kebencanaan-bnpb}"

case "$id" in
  *[!A-Za-z0-9._:-]*) echo "correlation id may only hold letters, digits, and . _ : -" >&2; exit 1 ;;
esac

found=$(mktemp)
trap 'rm -f "$found"' EXIT
for pod in $(kubectl -n "$namespace" get pods -o name); do
  name=${pod#pod/}
  for container in $(kubectl -n "$namespace" get "$pod" -o jsonpath='{.spec.containers[*].name}'); do
    kubectl -n "$namespace" logs "$pod" -c "$container" --since="$since" 2>/dev/null \
      | grep -F "$id" \
      | sed "s|^|$name/$container |" >> "$found" || true
  done
done

if [ ! -s "$found" ]; then
  echo "no log line holds $id in the last $since" >&2
  exit 1
fi
# The second field starts the JSON line, whose first key is "time", so a plain sort
# on it orders the lines in time.
sort -k2 "$found"
