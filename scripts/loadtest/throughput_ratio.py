"""Compare the read throughput of one and three Aggregators (P2.7).

P2.7 asks for three instances to answer at least 2.0 times what one instance
answers. The script lifts the Client API per identity rate limit, which would
otherwise hold every run near 100 requests per second, then runs throughput.js
against one Aggregator and against three, and writes ratio.json. The Aggregator
keeps its fixed CPU limit, so it is the part that saturates. The rate limit and
the replica count from before the run are restored afterwards.
"""
import argparse
import contextlib
import json
import subprocess
import sys
import time

try:
    from . import run, scale_during_load, token_broker
except ImportError:
    import run
    import scale_during_load
    import token_broker

CLIENT_API = "deployment/client-api"
# High enough that the per identity limit never rejects; MAX_CONCURRENT still applies.
UNLIMITED_RATE = {"RATE_LIMIT_RPS": "100000", "RATE_LIMIT_BURST": "100000"}
TARGET_RATIO = 2.0
MAX_ERROR_RATE = 0.01
READY_TIMEOUT_SECONDS = 180
# Lets polling leadership and connection pools settle after a scale before measuring.
WARMUP_SECONDS = 15


def summarize(metrics):
    """Picks the numbers the report needs from a k6 summary export."""
    latency = metrics.get("business_latency", {})
    return {
        "successful_per_second": round(metrics["successful_requests"]["rate"], 2),
        "successful_requests": metrics["successful_requests"]["count"],
        "system_error_rate": metrics["system_error_rate"]["value"],
        "controlled_429": metrics.get("controlled_429", {}).get("count", 0),
        "p95_ms": latency.get("p(95)"),
    }


def ratio_report(single, triple):
    """Compares two summaries; both runs must stay below 1% errors to count."""
    ratio = None
    if single["successful_per_second"]:
        ratio = round(triple["successful_per_second"] / single["successful_per_second"], 2)
    clean = max(single["system_error_rate"], triple["system_error_rate"]) < MAX_ERROR_RATE
    return {"one": single, "three": triple, "ratio": ratio, "target": TARGET_RATIO,
            "passes": ratio is not None and ratio >= TARGET_RATIO and clean}


def previous_values(listing, names):
    """Returns the current value of each name, or None for a name the deployment does not set."""
    found = run.env_values(listing, names)
    return {name: found.get(name) for name in names}


@contextlib.contextmanager
def client_api_unlimited():
    listing = run.kubectl("set", "env", CLIENT_API, "--list", capture_output=True, text=True).stdout
    previous = previous_values(listing, UNLIMITED_RATE)
    run.set_env(CLIENT_API, UNLIMITED_RATE)
    try:
        yield previous
    finally:
        run.set_env(CLIENT_API, previous)


def measure_throughput(replicas, cluster, base):
    """Runs throughput.js against replicas Aggregators and returns its summary."""
    cluster.scale(replicas)
    if scale_during_load.wait_for(cluster, replicas, READY_TIMEOUT_SECONDS) is None:
        raise RuntimeError(f"{replicas} Aggregator replicas were not ready within {READY_TIMEOUT_SECONDS}s")
    time.sleep(WARMUP_SECONDS)
    run.RESULTS = base / f"aggregator-{replicas}"
    run.RESULTS.mkdir(parents=True, exist_ok=True)
    run.run("throughput")
    metrics = json.loads((run.RESULTS / "throughput.json").read_text())["metrics"]
    return {"replicas": replicas, **summarize(metrics), "pods": cluster.pods()}


def measure_both(cluster, base):
    with client_api_unlimited() as previous, token_broker.running(run.api_url(), run.CLIENTS_FILE):
        single = measure_throughput(1, cluster, base)
        triple = measure_throughput(3, cluster, base)
    report = ratio_report(single, triple)
    report["client_api"] = {"set_during_run": UNLIMITED_RATE, "restored_to": previous}
    return report


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--output", required=True, help="Output directory relative to the repository root")
    args = parser.parse_args()
    run.runner_timeout("throughput")
    run.api_url()
    base = (run.ROOT / args.output).resolve()
    base.mkdir(parents=True, exist_ok=True)
    run.RESULTS = base
    run.write_environment()
    cluster = scale_during_load.Cluster()
    original = cluster.desired()
    try:
        report = measure_both(cluster, base)
    finally:
        cluster.scale(original)
    (base / "ratio.json").write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
    print(f"one {report['one']['successful_per_second']}/s, three {report['three']['successful_per_second']}/s, "
          f"ratio {report['ratio']}", flush=True)
    if not report["passes"]:
        raise RuntimeError(f"ratio {report['ratio']} is below {TARGET_RATIO} or a run reached 1% errors")


if __name__ == "__main__":
    try:
        main()
    except (RuntimeError, subprocess.SubprocessError) as error:
        print(str(error), file=sys.stderr)
        sys.exit(1)
