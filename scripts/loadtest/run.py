"""Run the k6 scenarios against the cluster and record the load generator's connections.

k6 runs natively on a machine outside the cluster (K6_BINARY, or k6 on PATH) and
reaches Client API and Auth Service through Traefik at API_URL, for example
http://192.168.56.11:30080. The token broker holds the client secrets from
env/demo-clients.json, so k6 never sees them. PVMBG gets a fixed 3 second delay
through kubectl for the run and its previous delay is restored afterwards.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
import contextlib
import json
import math
import os
from pathlib import Path
import re
import socket
import subprocess
import sys
import time
import urllib.parse

try:
    from . import token_broker
except ImportError:
    import token_broker

ROOT = Path(__file__).resolve().parents[2]
RESULTS = ROOT / "docs/evidence/integration/load"
K6 = os.environ.get("K6_BINARY") or "k6"
NAMESPACE = os.environ.get("KUBE_NAMESPACE", "sistem-informasi-kebencanaan-bnpb")
CLIENTS_FILE = ROOT / "env/demo-clients.json"
K6_OVERRIDE_VARS = (
    "VUS",
    "RAMP",
    "DURATION",
    "SLEEP",
    "OUTAGE_SECONDS",
    "RECOVERY_SECONDS",
    "OUTAGE_VUS",
    "RECOVERY_VUS",
    "K6_HTTP_TIMEOUT",
)
DEFAULT_DURATIONS = {"seismic-only": "60s", "sustained": "120s", "throughput": "60s"}
DEFAULT_SUSTAINED_RAMP = "60s"
DEFAULT_RUNNER_TIMEOUT_SECONDS = 240.0
RUNNER_TIMEOUT_MARGIN_SECONDS = 60.0
DURATION_PART = re.compile(r"(?P<value>\d+(?:\.\d+)?)(?P<unit>ms|s|m|h)")
PVMBG_DEPLOYMENT = "deployment/pvmbg-mock"
PVMBG_DELAY = {"PVMBG_DELAY_MIN": "3s", "PVMBG_DELAY_MAX": "3s"}
PVMBG_LOCAL_PORT = 18082
# Gives the Aggregator time to poll the restarted mock before measuring.
PVMBG_WARMUP_SECONDS = 10
MIN_CONNECTIONS = 50
MIN_CONNECTED_SECONDS = 60


def kubectl(*args, **kwargs):
    return subprocess.run(["kubectl", "-n", NAMESPACE, *args], check=True, **kwargs)


def scenario_overrides(duration=None):
    overrides = {key: os.environ[key] for key in K6_OVERRIDE_VARS if key in os.environ}
    if duration is not None:
        overrides["DURATION"] = duration
    return overrides


def apply_overrides(environment, overrides):
    result = environment.copy()
    result.update(overrides)
    return result


def parse_duration(value):
    text = str(value).strip()
    if not text:
        raise RuntimeError("duration must not be empty")
    total = 0.0
    position = 0
    multipliers = {"ms": 0.001, "s": 1.0, "m": 60.0, "h": 3600.0}
    for match in DURATION_PART.finditer(text):
        if match.start() != position:
            raise RuntimeError(f"invalid duration: {value}")
        total += float(match.group("value")) * multipliers[match.group("unit")]
        position = match.end()
    if position != len(text) or not math.isfinite(total) or total <= 0:
        raise RuntimeError(f"invalid duration: {value}")
    return total


def seconds_environment(name, default):
    raw = os.environ.get(name, str(default))
    try:
        value = float(raw)
    except ValueError as error:
        raise RuntimeError(f"{name} must be a non-negative number of seconds") from error
    if not math.isfinite(value) or value < 0:
        raise RuntimeError(f"{name} must be a non-negative number of seconds")
    return value


def expected_duration(name, duration=None):
    if name == "outage":
        # The restore and recovery scenarios start shortly after the outage.
        return seconds_environment("OUTAGE_SECONDS", 20) + seconds_environment("RECOVERY_SECONDS", 30) + 2
    selected = duration if duration is not None else os.environ.get("DURATION")
    hold = parse_duration(selected or DEFAULT_DURATIONS[name])
    if name == "sustained":
        # Users are added over RAMP before the hold starts.
        return parse_duration(os.environ.get("RAMP") or DEFAULT_SUSTAINED_RAMP) + hold
    return hold


def runner_timeout(name, duration=None):
    minimum = expected_duration(name, duration) + RUNNER_TIMEOUT_MARGIN_SECONDS
    configured = os.environ.get("K6_RUNNER_TIMEOUT")
    if configured:
        timeout = parse_duration(configured)
        if timeout < minimum:
            raise RuntimeError(
                f"K6_RUNNER_TIMEOUT for {name} must be at least {minimum:g}s "
                "(scenario duration plus 60s margin)"
            )
        return timeout
    return max(DEFAULT_RUNNER_TIMEOUT_SECONDS, minimum)


def api_url():
    url = os.environ.get("API_URL", "").rstrip("/")
    if not url:
        raise RuntimeError("set API_URL to the Traefik entry point, for example http://192.168.56.11:30080")
    return url


def k6_environment(overrides):
    environment = os.environ.copy()
    environment.update(API_URL=api_url(), PVMBG_URL=f"http://127.0.0.1:{PVMBG_LOCAL_PORT}")
    return apply_overrides(environment, overrides)


def target_of(url):
    """Returns the IP address and port k6 connects to for url."""
    parts = urllib.parse.urlsplit(url)
    return socket.gethostbyname(parts.hostname), parts.port or 80


def count_established(netstat_output, target):
    """Counts ESTABLISHED TCP connections whose remote end is target, an (ip, port) pair.

    Reads the output of `netstat -an` on Windows, Linux, and macOS. The remote
    address is the column before the state, written ip:port, [ip]:port, or ip.port.
    """
    ip, port = target
    remotes = {f"{ip}:{port}", f"[{ip}]:{port}", f"{ip}.{port}"}
    count = 0
    for line in netstat_output.splitlines():
        columns = line.split()
        if "ESTABLISHED" in columns[1:]:
            count += columns[columns.index("ESTABLISHED") - 1] in remotes
    return count


def longest_connected(samples, minimum):
    """Returns the longest stretch in seconds during which at least minimum connections were open."""
    beginning = None
    longest = 0.0
    for sample in samples:
        if sample["established_api_connections"] < minimum:
            beginning = None
            continue
        if beginning is None:
            beginning = sample["elapsed_seconds"]
        longest = max(longest, sample["elapsed_seconds"] - beginning)
    return longest


def sample_connections(target, started):
    output = subprocess.run(["netstat", "-an"], capture_output=True, text=True, check=True).stdout
    return {"elapsed_seconds": round(time.monotonic() - started, 2),
            "established_api_connections": count_established(output, target)}


def run(name, duration=None, connections=False):
    overrides = scenario_overrides(duration)
    deadline = runner_timeout(name, overrides.get("DURATION"))
    args = [K6, "run", "--quiet", "--summary-export", str(RESULTS / f"{name}.json"),
            str(ROOT / "scripts/loadtest" / f"{name}.js")]
    target = target_of(api_url()) if connections else None
    samples = []
    started = time.monotonic()
    with (RESULTS / f"{name}.txt").open("w", encoding="utf-8") as output:
        process = subprocess.Popen(args, cwd=ROOT, env=k6_environment(overrides),
                                   stdout=output, stderr=subprocess.STDOUT)
        try:
            while process.poll() is None:
                if time.monotonic() - started > deadline:
                    raise RuntimeError(f"{name} exceeded runner deadline of {deadline:.0f}s")
                if target:
                    samples.append(sample_connections(target, started))
                time.sleep(1)
        finally:
            if process.poll() is None:
                process.terminate()
                process.wait(timeout=20)
    if samples:
        (RESULTS / "connections.json").write_text(json.dumps(samples, indent=2)+"\n", encoding="utf-8")
    if process.returncode:
        raise RuntimeError(f"{name} failed; inspect its preserved output")
    check_timings(name)
    if connections:
        check_connections(samples)
    print(f"PASS {name}", flush=True)


def run_alongside(name, action, connections=False):
    """Runs scenario name while action runs in a background thread, and returns what action returns.

    action should write its own record, so the record survives a failed k6 run.
    """
    with ThreadPoolExecutor(max_workers=1) as executor:
        future = executor.submit(action)
        try:
            run(name, connections=connections)
        finally:
            outcome = future.result()
    return outcome


def check_timings(name):
    metrics = json.loads((RESULTS / f"{name}.json").read_text())["metrics"]
    invalid = [key for key, metric in metrics.items()
               if (key.startswith("http_req_") or key.startswith("business_latency"))
               and metric.get("min", 0) < 0]
    if invalid:
        raise RuntimeError(f"{name} recorded negative timings ({', '.join(invalid)}); "
                           "results are invalid, check the load-generator clock")


def check_connections(samples):
    # Counted on the k6 machine: through Traefik, Client API pods never see the k6 connections.
    longest = longest_connected(samples, MIN_CONNECTIONS)
    if longest < MIN_CONNECTED_SECONDS:
        raise RuntimeError(f"{MIN_CONNECTIONS} TCP sessions sustained only {longest:.2f}s; "
                           f"expected >={MIN_CONNECTED_SECONDS}s")


def env_values(listing, names):
    """Reads names from the output of `kubectl set env --list`."""
    values = {}
    for line in listing.splitlines():
        name, _, value = line.partition("=")
        if name in names:
            values[name] = value
    return values


def set_env(deployment, values):
    """Sets environment variables and waits for the rollout; a value of None removes the variable."""
    args = [f"{name}-" if value is None else f"{name}={value}" for name, value in values.items()]
    kubectl("set", "env", deployment, *args)
    kubectl("rollout", "status", deployment, "--timeout=120s")


@contextlib.contextmanager
def pvmbg_delay():
    """Gives PVMBG a fixed 3 second delay, then restores the delay it had before."""
    listing = kubectl("set", "env", PVMBG_DEPLOYMENT, "--list", capture_output=True, text=True).stdout
    previous = env_values(listing, PVMBG_DELAY)
    if set(previous) != set(PVMBG_DELAY):
        raise RuntimeError(f"{PVMBG_DEPLOYMENT} does not set {', '.join(PVMBG_DELAY)}")
    set_env(PVMBG_DEPLOYMENT, PVMBG_DELAY)
    try:
        time.sleep(PVMBG_WARMUP_SECONDS)
        yield
    finally:
        set_env(PVMBG_DEPLOYMENT, previous)


@contextlib.contextmanager
def pvmbg_port_forward():
    """Opens the PVMBG admin routes on 127.0.0.1, since Traefik does not expose them."""
    process = subprocess.Popen(["kubectl", "-n", NAMESPACE, "port-forward", "svc/pvmbg-mock",
                                f"{PVMBG_LOCAL_PORT}:8082"], stdout=subprocess.PIPE, text=True)
    try:
        if "Forwarding" not in process.stdout.readline():
            raise RuntimeError("kubectl port-forward to pvmbg-mock did not start")
        yield
    finally:
        process.terminate()
        process.wait(timeout=20)


def write_environment():
    with (RESULTS / "environment.txt").open("w", encoding="utf-8") as output:
        commands = ([K6, "version"], ["kubectl", "version", "--client"], ["kubectl", "get", "nodes", "-o", "wide"])
        for command in commands:
            subprocess.run(command, check=True, stdout=output, stderr=subprocess.STDOUT)
        output.write(f"API_URL={api_url()}\n")


def main():
    global RESULTS
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--output", default="docs/evidence/integration/load",
                        help="Output directory relative to repo root; use a new directory to preserve previous evidence")
    parser.add_argument("--skip-connection-check", action="store_true",
                        help="Skip the 50-TCP sustained check; for short smoke tests only")
    args = parser.parse_args()
    # Reject invalid deadlines and a missing entry point before changing the cluster.
    for name in ("seismic-only", "sustained", "outage"):
        runner_timeout(name)
    api = api_url()
    RESULTS = (ROOT / args.output).resolve()
    RESULTS.mkdir(parents=True, exist_ok=True)
    write_environment()
    with pvmbg_delay(), pvmbg_port_forward(), token_broker.running(api, CLIENTS_FILE) as broker:
        run("seismic-only")
        run("sustained", connections=not args.skip_connection_check)
        run("outage")
    (RESULTS / "token-broker.json").write_text(json.dumps(broker.counts) + "\n", encoding="utf-8")


if __name__ == "__main__":
    try:
        main()
    except (RuntimeError, subprocess.SubprocessError) as error:
        print(str(error), file=sys.stderr)
        sys.exit(1)
