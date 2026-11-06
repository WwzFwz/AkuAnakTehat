#!/bin/sh
# Creates every BNPB topic idempotently. Partition counts are fixed by docs/api/topics.md:
# changing them later remaps keys and breaks per-key ordering, so existing topics are
# only reconfigured, never repartitioned.
set -eu

BOOTSTRAP="${KAFKA_BOOTSTRAP:-kafka:9092}"
RF="${KAFKA_REPLICATION_FACTOR:-1}"
MIN_ISR="${KAFKA_MIN_ISR:-1}"
CATALOG_RF="${KAFKA_CATALOG_REPLICATION_FACTOR:-$RF}"
CATALOG_MIN_ISR="${KAFKA_CATALOG_MIN_ISR:-1}"
BIN="${KAFKA_BIN:-/opt/kafka/bin}"
MAX_BYTES=16777216
DAY_MS=86400000
WEEK_MS=604800000

ensure_topic() {
  topic="$1" partitions="$2" replicas="$3" min_isr="$4" policy="$5" retention="$6"
  "$BIN/kafka-topics.sh" --bootstrap-server "$BOOTSTRAP" --create --if-not-exists \
    --topic "$topic" --partitions "$partitions" --replication-factor "$replicas"
  "$BIN/kafka-configs.sh" --bootstrap-server "$BOOTSTRAP" --alter --entity-type topics \
    --entity-name "$topic" --add-config \
    "cleanup.policy=$policy,retention.ms=$retention,min.insync.replicas=$min_isr,max.message.bytes=$MAX_BYTES"
  actual=$("$BIN/kafka-topics.sh" --bootstrap-server "$BOOTSTRAP" --describe --topic "$topic" \
    | sed -n 's/.*PartitionCount: *\([0-9][0-9]*\).*/\1/p' | head -n 1)
  if [ "$actual" != "$partitions" ]; then
    echo "topic $topic has $actual partitions, expected $partitions" >&2
    exit 1
  fi
}

ensure_topic bnpb.poll.control.v1 2 "$RF" "$MIN_ISR" compact -1
ensure_topic bnpb.ingest.raw.v1 6 "$RF" "$MIN_ISR" delete "$DAY_MS"
ensure_topic bnpb.catalog.raw.v1 6 "$CATALOG_RF" "$CATALOG_MIN_ISR" delete "$DAY_MS"
ensure_topic bnpb.field-reports.v1 3 "$RF" "$MIN_ISR" delete "$WEEK_MS"
ensure_topic bnpb.satellite.raw.v1 1 "$RF" "$MIN_ISR" delete "$WEEK_MS"
ensure_topic bnpb.coastal.critical.v1 3 "$RF" "$MIN_ISR" delete "$WEEK_MS"
ensure_topic bnpb.hazard-events.v1 6 "$RF" "$MIN_ISR" delete "$WEEK_MS"
ensure_topic bnpb.hazard-events.v1.dlq 3 "$RF" "$MIN_ISR" delete "$WEEK_MS"
echo "topics ready"
