"""Runs the analytics dashboard on this laptop against a fake Aggregator.

One command starts both, opens the browser, and stops both on Ctrl+C:

    python scripts/demo/analytics_local.py                      # shard-2 unreachable
    python scripts/demo/analytics_local.py --scenario complete  # every unit answers
    python scripts/demo/analytics_local.py --scenario down      # Aggregator answers 503

While it runs, open http://127.0.0.1:18900/scenario/<name> to switch scenario without
a restart. The fake holds about 40 days of events with a fixed seed, honours from and
bucket like docs/api/analytics.md, and keeps every count consistent: the total equals
the sum of the series, of the severity rows, and of the area rows.
"""
import argparse
import json
import os
import random
import subprocess
import sys
import threading
import time
import urllib.request
import webbrowser
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlparse

ANALYTICS_KEY = "local-analytics-key"
SCENARIOS = ("complete", "partial", "down")
MISSING_UNIT = "shard-2"
UNITS = ("shard-1", "shard-2", "shard-3")
DAYS = 40
# Events per day, severity weights, and areas per hazard type.
PROFILES = {
    "SEISMIC": (6, {"NORMAL": 5, "WASPADA": 3, "SIAGA": 1, "AWAS": 0.3},
                ["Selatan Jawa", "Sulawesi Tengah", "Maluku Utara", "Sumatera Barat", "Nusa Tenggara Barat"]),
    "VOLCANIC": (1, {"NORMAL": 2, "WASPADA": 3, "SIAGA": 1, "AWAS": 0.2},
                 ["Jawa Timur", "Sumatera Utara", "Maluku Utara"]),
    "WILDFIRE": (3, {"WASPADA": 3, "SIAGA": 2, "AWAS": 1}, ["Kalimantan Tengah", "Riau", "Sumatera Selatan"]),
    "COASTAL": (0.3, {"WASPADA": 2, "SIAGA": 1, "AWAS": 0.5}, ["Pantai Selatan Jawa", "Teluk Palu"]),
}
TSUNAMI_SHARE = 0.03
ROOT = Path(__file__).resolve().parents[2]


def make_events(now, seed=7):
    """Returns a fixed list of events over the last DAYS days before now."""
    rng = random.Random(seed)
    events = []
    for hazard_type, (per_day, severities, areas) in PROFILES.items():
        for _ in range(int(per_day * DAYS)):
            occurred = now - timedelta(seconds=rng.uniform(0, DAYS * 86400))
            severity = rng.choices(list(severities), weights=list(severities.values()))[0]
            events.append({"type": hazard_type, "occurred_at": occurred, "severity": severity,
                           "area": rng.choice(areas), "unit": rng.choice(UNITS),
                           "tsunami": hazard_type == "SEISMIC" and rng.random() < TSUNAMI_SHARE})
    return events


def bucket_start(moment, bucket):
    if bucket == "hour":
        return moment.replace(minute=0, second=0, microsecond=0)
    return moment.replace(hour=0, minute=0, second=0, microsecond=0)


def summarize(events, query, partial, now):
    """Counts events the way the Aggregator does, leaving out the missing unit when partial."""
    bucket = query.get("bucket", "day")
    since = datetime.fromisoformat(query["from"].replace("Z", "+00:00")) if "from" in query else None
    kept = [e for e in events if (since is None or e["occurred_at"] >= since)
            and not (partial and e["unit"] == MISSING_UNIT)]
    totals, series, severity, areas = {}, {}, {}, {}
    for event in kept:
        types = [event["type"]] + (["TSUNAMI"] if event["tsunami"] else [])
        for hazard_type in types:
            totals[hazard_type] = totals.get(hazard_type, 0) + 1
            start = bucket_start(event["occurred_at"], bucket).strftime("%Y-%m-%dT%H:%M:%SZ")
            series.setdefault(hazard_type, {}).setdefault(start, 0)
            series[hazard_type][start] += 1
        key = (event["type"], event["severity"])
        severity[key] = severity.get(key, 0) + 1
        area_key = (event["area"], event["type"])
        areas[area_key] = areas.get(area_key, 0) + 1
    return {
        "from": query.get("from"), "to": None, "bucket": bucket,
        "generated_at": now.strftime("%Y-%m-%dT%H:%M:%SZ"),
        "total": sum(count for hazard_type, count in totals.items() if hazard_type != "TSUNAMI"),
        "totals": totals,
        "series": [{"hazard_type": t, "points": [{"start": s, "count": c} for s, c in sorted(points.items())]}
                   for t, points in sorted(series.items())],
        "by_severity": [{"hazard_type": t, "severity": s, "count": c} for (t, s), c in sorted(severity.items())],
        "by_area": [{"area_name": a, "hazard_type": t, "count": c}
                    for (a, t), c in sorted(areas.items(), key=lambda item: -item[1])],
        "partial": partial,
        "unavailable_units": [MISSING_UNIT] if partial else [],
    }


class FakeAggregator(ThreadingHTTPServer):
    def __init__(self, port, scenario):
        super().__init__(("127.0.0.1", port), FakeHandler)
        self.scenario = scenario
        self.now = datetime.now(timezone.utc)
        self.events = make_events(self.now)


class FakeHandler(BaseHTTPRequestHandler):
    def do_GET(self):
        url = urlparse(self.path)
        if url.path.startswith("/scenario/"):
            self.switch_scenario(url.path.rsplit("/", 1)[-1])
        elif url.path != "/internal/analytics/summary":
            self.reply(404, {"error": "not_found"})
        elif self.headers.get("X-Internal-Key") != ANALYTICS_KEY:
            self.reply(401, {"error": "invalid_credentials"})
        elif self.server.scenario == "down":
            self.reply(503, {"error": "dependency_unavailable"})
        else:
            query = {key: values[0] for key, values in parse_qs(url.query).items()}
            partial = self.server.scenario == "partial"
            self.reply(200, summarize(self.server.events, query, partial, self.server.now))

    def switch_scenario(self, name):
        if name not in SCENARIOS:
            self.reply(400, {"error": "unknown_scenario", "choices": list(SCENARIOS)})
            return
        self.server.scenario = name
        self.reply(200, {"scenario": name})

    def reply(self, status, body):
        payload = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def log_message(self, *args):
        pass


def start_fake(port, scenario):
    server = FakeAggregator(port, scenario)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return server


def build_dashboard():
    """Builds a binary, because stopping `go run` on Windows can leave its child running."""
    binary = ROOT / ".local" / ("analytics-dashboard.exe" if os.name == "nt" else "analytics-dashboard")
    env = dict(os.environ, GOWORK="off", GOTOOLCHAIN="local", GOCACHE=str(ROOT / ".local" / "go-cache"),
               GOMODCACHE=str(ROOT / ".local" / "go-mod-cache"))
    subprocess.run(["go", "build", "-o", str(binary), "./cmd/analytics-dashboard"],
                   cwd=ROOT / "services" / "analytics-dashboard", env=env, check=True)
    return binary


def start_dashboard(binary, port, aggregator_port):
    env = dict(os.environ, HTTP_ADDR=f"127.0.0.1:{port}", AGGREGATOR_URL=f"http://127.0.0.1:{aggregator_port}",
               ANALYTICS_KEY=ANALYTICS_KEY)
    return subprocess.Popen([str(binary)], env=env, stdout=subprocess.DEVNULL)


def wait_until_up(url, seconds=20):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        try:
            with urllib.request.urlopen(url, timeout=1):
                return
        except OSError:
            time.sleep(0.3)
    raise SystemExit(f"dashboard did not answer at {url}")


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--scenario", choices=SCENARIOS, default="partial")
    parser.add_argument("--port", type=int, default=8095, help="dashboard port")
    parser.add_argument("--aggregator-port", type=int, default=18900, help="fake Aggregator port")
    parser.add_argument("--no-browser", action="store_true", help="do not open the browser")
    args = parser.parse_args()

    fake = start_fake(args.aggregator_port, args.scenario)
    dashboard = start_dashboard(build_dashboard(), args.port, args.aggregator_port)
    url = f"http://127.0.0.1:{args.port}/"
    try:
        wait_until_up(url)
        print(f"Dashboard: {url}  (scenario: {args.scenario})")
        print(f"Switch scenario: http://127.0.0.1:{args.aggregator_port}/scenario/<complete|partial|down>")
        print("Press Ctrl+C to stop.")
        if not args.no_browser:
            webbrowser.open(url)
        dashboard.wait()
    except KeyboardInterrupt:
        pass
    finally:
        dashboard.terminate()
        fake.shutdown()


if __name__ == "__main__":
    sys.exit(main())
