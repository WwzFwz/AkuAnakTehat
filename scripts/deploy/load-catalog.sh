#!/bin/sh
# Loads the historical earthquake catalog into the cluster (P1.1) with a one-off pod
# that runs the Aggregator image's catalog-loader and is removed when it finishes.
#   sh scripts/deploy/load-catalog.sh <file> [-format json|jsonl|csv] [-columns field=column,...]
#   sh scripts/deploy/load-catalog.sh -count 30000 -seed 42      # synthetic catalog
# A file is streamed through stdin, so its size is not bound by a ConfigMap. The pod
# carries a role label and Appendix B resources like every other workload, and the
# Kafka client label that the NetworkPolicy in front of the brokers requires.
set -eu

namespace=sistem-informasi-kebencanaan-bnpb
image="${REGISTRY:-ghcr.io/wwzfwz}/akuanaktehat-aggregator:${TAG:-milestone-2}"
brokers=kafka-0.kafka:9092,kafka-1.kafka:9092,kafka-2.kafka:9092
name="catalog-loader-$(date +%s)"

file=""
if [ "$#" -gt 0 ] && [ "${1#-}" = "$1" ]; then
  file="$1"
  shift
  if [ ! -r "$file" ]; then
    echo "cannot read catalog file $file" >&2
    exit 1
  fi
  set -- -file /dev/stdin "$@"
fi

json_args() {
  # json_args ARG... prints the arguments as a JSON array of strings.
  out=""
  for arg in "$@"; do
    escaped=$(printf '%s' "$arg" | sed 's/\\/\\\\/g; s/"/\\"/g')
    out="$out${out:+,}\"$escaped\""
  done
  printf '[%s]' "$out"
}

overrides=$(cat <<EOF
{"apiVersion":"v1","metadata":{"labels":{"app.kubernetes.io/name":"catalog-loader","role":"other","bnpb.io/kafka-client":"true"}},
 "spec":{"priorityClassName":"bnpb-best-effort","restartPolicy":"Never","containers":[{"name":"$name","image":"$image",
 "command":["/catalog-loader"],"args":$(json_args "$@"),"stdin":true,"stdinOnce":true,
 "env":[{"name":"KAFKA_BROKERS","value":"$brokers"}],
 "resources":{"requests":{"memory":"128Mi","cpu":"100m"},"limits":{"memory":"256Mi"}}}]}}
EOF
)

run() {
  kubectl -n "$namespace" run "$name" --image="$image" --restart=Never --rm -i --quiet --overrides="$overrides"
}

if [ -n "$file" ]; then
  run < "$file"
else
  run < /dev/null
fi
