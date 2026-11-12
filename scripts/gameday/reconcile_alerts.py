"""Reconciles critical alerts with receipts for P5.1 and the alert SLO (P5.8).

Reads every alert from the Notifier's internal GET /alerts, keeps the critical ones,
and reports which have no receipt and how long the first receipt took after
received_at. With --receipts, it also checks the JSON lines written by
`field-cli alerts --receipts-file` for one device.

    kubectl -n sistem-informasi-kebencanaan-bnpb port-forward svc/notifier 18092:8092
    py scripts/gameday/reconcile_alerts.py --notifier-url http://127.0.0.1:18092 \
        --receipts receipts.jsonl --output docs/evidence/m2-<tanggal>/alerts.json

Exits 1 when a critical alert has no receipt.
"""
import argparse
import json
import math
import sys
import urllib.request
from datetime import datetime

SLO_SECONDS = 5.0


def fetch_alerts(base_url, page_size=1000):
    """Returns every alert, following next_after until it is null."""
    alerts, after = [], 0
    while True:
        url = f"{base_url.rstrip('/')}/alerts?after={after}&limit={page_size}"
        with urllib.request.urlopen(url, timeout=10) as response:
            page = json.load(response)
        alerts.extend(page.get("items") or [])
        after = page.get("next_after")
        if after is None:
            return alerts


def load_critical_events(alerts):
    return [a for a in alerts if a.get("path") == "critical"]


def load_receipts(path):
    """Returns the alert_ids confirmed in a field-cli receipts file."""
    confirmed = set()
    with open(path, encoding="utf-8") as lines:
        for line in lines:
            line = line.strip()
            if line:
                confirmed.add(json.loads(line)["alert_id"])
    return confirmed


def find_missing_receipts(events, device_receipts=None):
    """Critical alerts nobody confirmed, or this device did not confirm."""
    missing = []
    for event in events:
        unconfirmed = not event.get("receipts")
        if device_receipts is not None:
            unconfirmed = unconfirmed or event["alert_id"] not in device_receipts
        if unconfirmed:
            missing.append(event["alert_id"])
    return missing


def parse_time(text):
    return datetime.fromisoformat(text.replace("Z", "+00:00"))


def delivery_seconds(events):
    seconds = []
    for event in events:
        if event.get("first_receipt_at") and event.get("received_at"):
            delta = parse_time(event["first_receipt_at"]) - parse_time(event["received_at"])
            seconds.append(delta.total_seconds())
    return sorted(seconds)


def percentile(sorted_values, fraction):
    if not sorted_values:
        return None
    index = max(0, math.ceil(fraction * len(sorted_values)) - 1)
    return sorted_values[index]


def summarize(events, device_receipts=None):
    seconds = delivery_seconds(events)
    within = sum(1 for s in seconds if s <= SLO_SECONDS)
    return {
        "critical_alerts": len(events),
        "confirmed": len(seconds),
        "missing_receipts": find_missing_receipts(events, device_receipts),
        "p50_seconds": percentile(seconds, 0.50),
        "p95_seconds": percentile(seconds, 0.95),
        "max_seconds": seconds[-1] if seconds else None,
        "within_slo": within,
        "slo_seconds": SLO_SECONDS,
    }


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--notifier-url", default="http://127.0.0.1:18092")
    parser.add_argument("--receipts", help="receipts JSON lines written by field-cli alerts")
    parser.add_argument("--output", help="write the summary as JSON here")
    args = parser.parse_args(argv)
    events = load_critical_events(fetch_alerts(args.notifier_url))
    device = load_receipts(args.receipts) if args.receipts else None
    summary = summarize(events, device)
    text = json.dumps(summary, indent=2)
    print(text)
    if args.output:
        with open(args.output, "w", encoding="utf-8") as out:
            out.write(text + "\n")
    return 1 if summary["missing_receipts"] else 0


if __name__ == "__main__":
    sys.exit(main())
