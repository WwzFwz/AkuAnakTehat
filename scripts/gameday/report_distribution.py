"""Reports how HazardEvents spread over shards and nodes, for P1.1 and P1.2.

Counts the rows of every shard on its primary, finds the nodes that hold each shard's
copies, and prints the share of all HazardEvents each node holds. P1.1 holds when no
node holds 100%.

    py scripts/gameday/report_distribution.py --output docs/evidence/m2-<tanggal>/distribution.json
"""
import argparse
import json
import subprocess
import sys

NAMESPACE = "sistem-informasi-kebencanaan-bnpb"
SHARDS = ("pg-shard-1", "pg-shard-2", "pg-shard-3")


def kubectl(namespace, *args):
    result = subprocess.run(["kubectl", "-n", namespace, *args], capture_output=True, text=True, check=True)
    return result.stdout


def shard_pods(namespace, shard):
    """Returns (pod, node, patroni role) for every copy of shard."""
    out = kubectl(namespace, "get", "pods", "-l", f"cluster-name={shard}", "-o", "json")
    pods = []
    for item in json.loads(out)["items"]:
        labels = item["metadata"].get("labels", {})
        pods.append((item["metadata"]["name"], item["spec"].get("nodeName"), labels.get("patroni-role", "")))
    return pods


def count_rows(namespace, pod):
    """Counts HazardEvents per source on one PostgreSQL pod."""
    sql = "SELECT source, count(*) FROM hazard_events GROUP BY source ORDER BY source"
    out = kubectl(namespace, "exec", pod, "-c", "postgres", "--", "psql", "-U", "postgres", "-d", "bnpb", "-tAF,", "-c", sql)
    counts = {}
    for line in out.splitlines():
        if line.strip():
            source, n = line.split(",")
            counts[source] = int(n)
    return counts


def distribution(shard_counts, placements):
    """Combines {shard: {source: rows}} and {shard: [nodes]} into per-node shares."""
    total = sum(sum(c.values()) for c in shard_counts.values())
    nodes = {}
    for shard, held_by in placements.items():
        rows = sum(shard_counts.get(shard, {}).values())
        for node in held_by:
            entry = nodes.setdefault(node, {"shards": [], "rows": 0})
            entry["shards"].append(shard)
            entry["rows"] += rows
    for entry in nodes.values():
        entry["share"] = round(entry["rows"] / total, 4) if total else 0.0
    holds_all = [n for n, e in nodes.items() if total and e["rows"] >= total]
    return {"total_rows": total, "per_shard": shard_counts, "per_node": nodes, "nodes_holding_everything": holds_all}


def collect(namespace):
    shard_counts, placements = {}, {}
    for shard in SHARDS:
        pods = shard_pods(namespace, shard)
        placements[shard] = sorted({node for _, node, _ in pods if node})
        primary = next((pod for pod, _, role in pods if role == "master"), None)
        shard_counts[shard] = count_rows(namespace, primary) if primary else {}
    return distribution(shard_counts, placements)


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--namespace", default=NAMESPACE)
    parser.add_argument("--output", help="write the report as JSON here")
    args = parser.parse_args(argv)
    report = collect(args.namespace)
    text = json.dumps(report, indent=2)
    print(text)
    if args.output:
        with open(args.output, "w", encoding="utf-8") as out:
            out.write(text + "\n")
    return 1 if report["nodes_holding_everything"] else 0


if __name__ == "__main__":
    sys.exit(main())
