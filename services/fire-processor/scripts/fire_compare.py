"""Compares our WILDFIRE HazardEvents with the assistants' reference result (P4.6).

Our side comes from the Audit API, or from a saved JSON file of its items. The
reference is a JSON array, a JSON object with "items", or JSON lines; each fire needs
detection_keys, either at the top level or inside attributes. Fires are matched by
their detection keys, so identifiers on the two sides may differ.

    python services/fire-processor/scripts/fire_compare.py \\
        --audit-url http://<node>:30080 --reference reference.json --out docs/evidence/p4/compare.md

The audit token is read from the AUDIT_TOKEN environment variable and never printed.
"""
import argparse
import json
import os
import sys
import urllib.parse
import urllib.request
from collections import Counter

ACTIVE = {"active", None}


def load_items(path):
    with open(path, encoding="utf-8") as handle:
        text = handle.read().strip()
    if not text:
        return []
    try:
        data = json.loads(text)
    except json.JSONDecodeError:
        return [json.loads(line) for line in text.splitlines() if line.strip()]
    if isinstance(data, list):
        return data
    return data.get("items", [data])


def fetch_audit(base_url, token):
    items, cursor = [], None
    while True:
        query = {"source": "SATELIT", "limit": "1000"}
        if cursor:
            query["cursor"] = cursor
        request = urllib.request.Request(f"{base_url}/internal/audit/events?{urllib.parse.urlencode(query)}",
                                         headers={"Authorization": f"Bearer {token}"})
        with urllib.request.urlopen(request, timeout=30) as response:
            page = json.load(response)
        if page.get("partial"):
            print(f"warning: partial answer, unavailable units {page.get('unavailable_units')}", file=sys.stderr)
        items.extend(page.get("items", []))
        cursor = page.get("next_cursor")
        if not cursor:
            return items


def keys_of(item):
    attributes = item.get("attributes") or {}
    return frozenset(item.get("detection_keys") or attributes.get("detection_keys") or [])


def status_of(item):
    return (item.get("attributes") or {}).get("fire_status")


def match(ours, reference):
    """Pairs every reference fire with the our fires that share a detection key."""
    owner = {}
    for index, keys in enumerate(ours):
        for key in keys:
            owner[key] = index
    outcome = Counter()
    used = set()
    details = []
    for ref_keys in reference:
        partners = {owner[key] for key in ref_keys if key in owner}
        used |= partners
        if not partners:
            outcome["only_reference"] += 1
            details.append(("only_reference", ref_keys, set()))
        elif len(partners) > 1:
            outcome["split_in_ours"] += 1
            details.append(("split_in_ours", ref_keys, partners))
        elif ours[next(iter(partners))] == ref_keys:
            outcome["exact"] += 1
        else:
            outcome["different_members"] += 1
            details.append(("different_members", ref_keys, partners))
    outcome["only_ours"] = len(set(range(len(ours))) - used)
    return outcome, details


def explain(details, ours, late_keys):
    """Names a likely cause for each mismatch, from the facts this script can see."""
    causes = Counter()
    for kind, ref_keys, partners in details:
        our_keys = frozenset().union(*(ours[i] for i in partners)) if partners else frozenset()
        missing = ref_keys - our_keys
        if missing and missing <= late_keys:
            causes["detections arrived after our lateness limit"] += 1
        elif kind == "split_in_ours":
            causes["fire split differently (retract, update, or 1.0 km boundary)"] += 1
        elif kind == "only_reference":
            causes["detections absent or excluded on our side (confidence, retract, late)"] += 1
        else:
            causes["member set differs (update to confidence l, retract, or boundary)"] += 1
    return causes


def report(outcome, causes, counts):
    lines = ["# Perbandingan kebakaran dengan referensi", "", "| Ukuran | Nilai |", "| --- | --- |"]
    lines += [f"| {name} | {value} |" for name, value in counts.items()]
    lines += ["", "| Hasil pencocokan | Jumlah |", "| --- | --- |"]
    lines += [f"| {name} | {value} |" for name, value in sorted(outcome.items())]
    lines += ["", "| Dugaan penyebab selisih | Jumlah |", "| --- | --- |"]
    lines += [f"| {name} | {value} |" for name, value in causes.most_common()]
    return "\n".join(lines) + "\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("--audit-url", help="Aggregator entry point, for example http://192.168.56.11:30080")
    source.add_argument("--ours", help="saved JSON of our Audit API items")
    parser.add_argument("--reference", required=True)
    parser.add_argument("--late-keys", help="optional file with one late detection key per line")
    parser.add_argument("--out", help="write the Markdown report here")
    args = parser.parse_args()
    if args.audit_url:
        token = os.environ.get("AUDIT_TOKEN")
        if not token:
            parser.error("AUDIT_TOKEN must be set to read the Audit API")
        ours_items = fetch_audit(args.audit_url.rstrip("/"), token)
    else:
        ours_items = load_items(args.ours)
    reference = [keys_of(item) for item in load_items(args.reference) if keys_of(item)]
    active = [keys_of(item) for item in ours_items if status_of(item) in ACTIVE and keys_of(item)]
    late = set()
    if args.late_keys:
        with open(args.late_keys, encoding="utf-8") as handle:
            late = {line.strip() for line in handle if line.strip()}
    outcome, details = match(active, reference)
    statuses = Counter(status_of(item) or "active" for item in ours_items)
    counts = {"kebakaran referensi": len(reference), "kebakaran kami (active)": len(active)}
    counts.update({f"kebakaran kami ({status})": n for status, n in sorted(statuses.items()) if status != "active"})
    text = report(outcome, explain(details, active, frozenset(late)), counts)
    if args.out:
        with open(args.out, "w", encoding="utf-8") as handle:
            handle.write(text)
    print(text)


if __name__ == "__main__":
    main()
