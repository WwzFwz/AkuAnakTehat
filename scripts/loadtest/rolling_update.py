"""Roll a new Aggregator version during load and count failed requests (P2.8).

P2.8 asks for the Aggregator version to change during a load test without a
single failed request. While sustained.js holds its load, the script sets
deployment/aggregator to --image, waits for the rollout, then rolls back with
kubectl rollout undo, which also tests that rollback is safe. Both rollouts must
finish inside the hold. A failed request is any answer other than 200 or a
controlled 429, connection errors included, and the run passes only with none.
"""
import argparse
import json
import os
import subprocess
import sys
import time

try:
    from . import run, scale_during_load, token_broker
except ImportError:
    import run
    import scale_during_load
    import token_broker

DEPLOYMENT = "deployment/aggregator"
CONTAINER = "aggregator"
# Two rollouts of three pods with maxSurge 1 do not fit in the 120 second P2.6 hold.
DEFAULT_HOLD = "300s"


class Rollout:
    """The kubectl calls that change the Aggregator version to image and back."""

    def __init__(self, image):
        self.image = image

    def current_image(self):
        path = f'jsonpath={{.spec.template.spec.containers[?(@.name=="{CONTAINER}")].image}}'
        return run.kubectl("get", DEPLOYMENT, "-o", path, capture_output=True, text=True).stdout.strip()

    def set_image(self):
        run.kubectl("set", "image", DEPLOYMENT, f"{CONTAINER}={self.image}")

    def undo(self):
        run.kubectl("rollout", "undo", DEPLOYMENT)

    def wait(self, timeout):
        """Returns the seconds the rollout took; kubectl fails when timeout passes first."""
        started = time.monotonic()
        run.kubectl("rollout", "status", DEPLOYMENT, f"--timeout={max(1, int(timeout))}s")
        return round(time.monotonic() - started, 2)

    def pods(self):
        output = run.kubectl("get", "pods", "-l", scale_during_load.POD_SELECTOR, "-o", "json",
                             capture_output=True, text=True).stdout
        return images_from(output)


def images_from(output):
    """Returns name, node, image, and whether it is terminating for each pod in `kubectl get pods -o json`."""
    pods = []
    for item in json.loads(output)["items"]:
        images = [c["image"] for c in item["spec"]["containers"] if c["name"] == CONTAINER]
        pods.append({"name": item["metadata"]["name"], "node": item["spec"].get("nodeName"),
                     "image": images[0] if images else None,
                     "terminating": "deletionTimestamp" in item["metadata"]})
    return pods


def run_rollouts(rollout, hold_seconds, records):
    """Rolls to the new image and back, appending one record per rollout to records."""
    started = time.monotonic()
    for action, change in (("set-image", rollout.set_image), ("undo", rollout.undo)):
        remaining = hold_seconds - (time.monotonic() - started)
        if remaining <= 0:
            raise RuntimeError(f"the load hold ended before the {action} rollout could start")
        step_start = round(time.monotonic() - started, 2)
        change()
        took = rollout.wait(remaining)
        records.append({"action": action, "image": rollout.current_image(), "started_at_seconds": step_start,
                        "completed_after_seconds": took, "pods": rollout.pods()})


def rollouts_after_ramp(rollout, hold_seconds):
    scale_during_load.wait_for_ramp()
    records = []
    try:
        run_rollouts(rollout, hold_seconds, records)
    finally:
        (run.RESULTS / "rollouts.json").write_text(json.dumps(records, indent=2) + "\n", encoding="utf-8")
    return records


def count_failed_requests(metrics):
    """Reads failed, checked, 429, and successful counts from a k6 summary export."""
    errors = metrics["system_error_rate"]
    return {"failed": errors["passes"], "checked": errors["passes"] + errors["fails"],
            "controlled_429": metrics.get("controlled_429", {}).get("count", 0),
            "successful": metrics["successful_requests"]["count"]}


def restore(rollout, original):
    """Puts the original image back when a failure stopped the run before its rollback."""
    if rollout.current_image() != original:
        run.kubectl("set", "image", DEPLOYMENT, f"{CONTAINER}={original}")
        rollout.wait(run.parse_duration("5m"))


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--output", required=True, help="Output directory relative to the repository root")
    parser.add_argument("--image", required=True, help="The new Aggregator image, for example ghcr.io/...:<tag>")
    args = parser.parse_args()
    os.environ.setdefault("DURATION", DEFAULT_HOLD)
    hold = run.parse_duration(os.environ["DURATION"])
    run.runner_timeout("sustained")
    api = run.api_url()
    run.RESULTS = (run.ROOT / args.output).resolve()
    run.RESULTS.mkdir(parents=True, exist_ok=True)
    rollout = Rollout(args.image)
    original = rollout.current_image()
    if original == args.image:
        raise RuntimeError(f"the Aggregator already runs {args.image}; pass a different version")
    run.write_environment()
    try:
        with token_broker.running(api, run.CLIENTS_FILE):
            run.run_alongside("sustained", lambda: rollouts_after_ramp(rollout, hold))
    finally:
        restore(rollout, original)
    result = count_failed_requests(json.loads((run.RESULTS / "sustained.json").read_text())["metrics"])
    (run.RESULTS / "failures.json").write_text(json.dumps(result, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(result), flush=True)
    if result["failed"]:
        raise RuntimeError(f"{result['failed']} of {result['checked']} requests failed during the rollouts")


if __name__ == "__main__":
    try:
        main()
    except (RuntimeError, subprocess.SubprocessError) as error:
        print(str(error), file=sys.stderr)
        sys.exit(1)
