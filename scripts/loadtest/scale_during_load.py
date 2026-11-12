"""Scale the Aggregator 3, 5, then 2 while 10000 virtual users hold their load (P2.6).

Runs sustained.js through run.py against API_URL. Once the users are ramped up,
a background thread scales deployment/aggregator through each step, waits for
the ready replicas, and records when they were ready and on which nodes the pods
run. The replica count from before the run is restored afterwards. The k6
thresholds fail the run when errors other than controlled rejections reach 1%.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import os
import subprocess
import sys
import time

try:
    from . import run, token_broker
except ImportError:
    import run
    import token_broker

DEPLOYMENT = "deployment/aggregator"
POD_SELECTOR = "app.kubernetes.io/name=aggregator"
DEFAULT_STEPS = "3,5,2"
DEFAULT_PAUSE_SECONDS = 40
POLL_SECONDS = 1


class Cluster:
    """The kubectl calls one scale step needs."""

    def scale(self, replicas):
        run.kubectl("scale", DEPLOYMENT, f"--replicas={replicas}")

    def counts(self):
        output = run.kubectl("get", DEPLOYMENT, "-o", "jsonpath={.status.replicas} {.status.readyReplicas}",
                             capture_output=True, text=True).stdout
        return parse_counts(output)

    def pods(self):
        output = run.kubectl("get", "pods", "-l", POD_SELECTOR, "-o", "json", capture_output=True, text=True).stdout
        return pods_from(output)

    def desired(self):
        output = run.kubectl("get", DEPLOYMENT, "-o", "jsonpath={.spec.replicas}",
                             capture_output=True, text=True).stdout
        return int(output)


def parse_counts(output):
    """Reads "<replicas> <ready>" from kubectl; an empty field means 0."""
    fields = output.split()
    replicas = int(fields[0]) if fields else 0
    ready = int(fields[1]) if len(fields) > 1 else 0
    return replicas, ready


def pods_from(output):
    """Returns name, node, and readiness of each pod in `kubectl get pods -o json`."""
    pods = []
    for item in json.loads(output)["items"]:
        conditions = item.get("status", {}).get("conditions", [])
        ready = any(c["type"] == "Ready" and c["status"] == "True" for c in conditions)
        pods.append({"name": item["metadata"]["name"], "node": item["spec"].get("nodeName"), "ready": ready})
    return pods


def parse_steps(text):
    steps = [int(part) for part in text.split(",") if part.strip()]
    if not steps or min(steps) < 1:
        raise RuntimeError(f"steps must be positive replica counts, got {text!r}")
    return steps


def check_plan(steps, pause_seconds, hold_seconds):
    """Rejects a plan whose last step would start after the hold has ended."""
    last_start = pause_seconds * (len(steps) - 1)
    if pause_seconds <= 0 or last_start >= hold_seconds:
        raise RuntimeError(f"{len(steps)} steps {pause_seconds:g}s apart do not fit in a {hold_seconds:g}s hold")


def wait_for(cluster, replicas, timeout):
    """Returns seconds until exactly replicas pods exist and all are ready, or None after timeout."""
    started = time.monotonic()
    while time.monotonic() - started < timeout:
        if cluster.counts() == (replicas, replicas):
            return round(time.monotonic() - started, 2)
        time.sleep(POLL_SECONDS)
    return None


def run_scale_steps(steps, pause_seconds, cluster):
    """Starts one step every pause_seconds and records how each one went."""
    records = []
    started = time.monotonic()
    for index, replicas in enumerate(steps):
        time.sleep(max(0.0, started + index * pause_seconds - time.monotonic()))
        step_start = round(time.monotonic() - started, 2)
        cluster.scale(replicas)
        ready_after = wait_for(cluster, replicas, pause_seconds)
        records.append({"replicas": replicas, "started_at_seconds": step_start,
                        "ready_after_seconds": ready_after, "pods": cluster.pods()})
    return records


def scale_after_ramp(steps, pause_seconds, cluster):
    time.sleep(run.parse_duration(os.environ.get("RAMP") or run.DEFAULT_SUSTAINED_RAMP))
    return run_scale_steps(steps, pause_seconds, cluster)


def run_with_scaling(steps, pause_seconds, cluster):
    """Runs sustained.js and the scale steps side by side, and returns the step records."""
    with ThreadPoolExecutor(max_workers=1) as executor:
        scaling = executor.submit(scale_after_ramp, steps, pause_seconds, cluster)
        try:
            run.run("sustained", connections=True)
        finally:
            records = scaling.result()
            (run.RESULTS / "scale-steps.json").write_text(json.dumps(records, indent=2) + "\n", encoding="utf-8")
    return records


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--output", required=True, help="Output directory relative to the repository root")
    parser.add_argument("--steps", default=DEFAULT_STEPS, help="Replica counts, comma separated")
    parser.add_argument("--pause", type=float, default=DEFAULT_PAUSE_SECONDS, help="Seconds between steps")
    args = parser.parse_args()
    steps = parse_steps(args.steps)
    hold = run.parse_duration(os.environ.get("DURATION") or run.DEFAULT_DURATIONS["sustained"])
    check_plan(steps, args.pause, hold)
    run.runner_timeout("sustained")
    api = run.api_url()
    run.RESULTS = (run.ROOT / args.output).resolve()
    run.RESULTS.mkdir(parents=True, exist_ok=True)
    run.write_environment()
    cluster = Cluster()
    original = cluster.desired()
    try:
        with token_broker.running(api, run.CLIENTS_FILE) as broker:
            run_with_scaling(steps, args.pause, cluster)
        (run.RESULTS / "token-broker.json").write_text(json.dumps(broker.counts) + "\n", encoding="utf-8")
    finally:
        cluster.scale(original)


if __name__ == "__main__":
    try:
        main()
    except (RuntimeError, subprocess.SubprocessError) as error:
        print(str(error), file=sys.stderr)
        sys.exit(1)
