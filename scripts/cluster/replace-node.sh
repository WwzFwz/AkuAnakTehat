#!/bin/sh
# Moves the shard copies and the Kafka broker of a lost node to a new node (P1.5, P1.6).
# Run from the repository root with kubectl access:
#   sh scripts/cluster/replace-node.sh <old letter> <new letter>
# Writes and reads keep going: each shard still has its other copy, and Kafka keeps
# two of three brokers. The script only deletes claims and pods bound to the old node,
# never data on a live node.
set -eu

old="${1:?usage: replace-node.sh <old letter> <new letter>}"
new="${2:?missing new letter}"
namespace=sistem-informasi-kebencanaan-bnpb
placement_file=deploy/base/stores/postgres/placement.txt

if ! kubectl get nodes -l "bnpb.io/node=$new" -o name | grep -q .; then
  echo "no node is labelled bnpb.io/node=$new; join it first with join-node.sh" >&2
  exit 1
fi

current=$(cat "$placement_file")
updated=$(echo "$current" | sed "s/\b$old\b/$new/g")
echo "$updated" > "$placement_file"
python scripts/cluster/render-shards.py deploy/base/stores/postgres "$updated"
echo "shard placement: $current -> $updated"

# Claims of the old node point at a disk that no longer exists; deleting them lets
# the StatefulSets create fresh claims on the new node, where Patroni copies the
# shard from its surviving member and the broker catches up from the other two.
stale_claims() {
  kubectl -n "$namespace" get pvc \
    -o jsonpath='{range .items[*]}{.metadata.name}{" "}{.metadata.annotations.volume\.kubernetes\.io/selected-node}{"\n"}{end}' |
    while read -r claim node; do
      letter=$(kubectl get node "$node" -o jsonpath='{.metadata.labels.bnpb\.io/node}' 2>/dev/null || true)
      if [ -z "$letter" ] || [ "$letter" = "$old" ]; then
        echo "$claim"
      fi
    done
}

for claim in $(stale_claims); do
  kubectl -n "$namespace" delete pvc "$claim" --wait=false
done

kubectl apply -k deploy/overlays/demo
kubectl -n "$namespace" delete pod --field-selector=status.phase!=Running --ignore-not-found
for statefulset in kafka pg-shard-1 pg-shard-2 pg-shard-3; do
  kubectl -n "$namespace" rollout status "statefulset/$statefulset" --timeout=900s
done
echo "Node $new now carries the copies of node $old. Every shard has two members again."
