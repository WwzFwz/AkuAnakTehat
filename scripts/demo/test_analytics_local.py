"""Checks that the fake Aggregator answers like docs/api/analytics.md and stays consistent."""
import importlib.util
import json
import urllib.error
import urllib.request
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

spec = importlib.util.spec_from_file_location("analytics_local", Path(__file__).with_name("analytics_local.py"))
local = importlib.util.module_from_spec(spec)
spec.loader.exec_module(local)

NOW = datetime(2026, 11, 14, 12, 0, tzinfo=timezone.utc)


def summary(query=None, partial=False):
    return local.summarize(local.make_events(NOW), query or {}, partial, NOW)


class Counts(unittest.TestCase):
    def test_total_leaves_tsunami_out(self):
        result = summary()

        without_tsunami = sum(count for kind, count in result["totals"].items() if kind != "TSUNAMI")
        self.assertEqual(result["total"], without_tsunami)

    def test_series_add_up_to_totals(self):
        result = summary()

        for line in result["series"]:
            self.assertEqual(sum(p["count"] for p in line["points"]), result["totals"][line["hazard_type"]])

    def test_severity_rows_add_up_to_the_total(self):
        result = summary()

        self.assertEqual(sum(row["count"] for row in result["by_severity"]), result["total"])

    def test_area_rows_add_up_to_the_total(self):
        result = summary()

        self.assertEqual(sum(row["count"] for row in result["by_area"]), result["total"])

    def test_from_keeps_only_later_events(self):
        week_ago = (NOW - timedelta(days=7)).strftime("%Y-%m-%dT%H:%M:%SZ")

        self.assertLess(summary({"from": week_ago})["total"], summary()["total"])

    def test_hour_buckets_start_on_the_hour(self):
        result = summary({"bucket": "hour"})

        self.assertTrue(all(p["start"].endswith(":00:00Z") for line in result["series"] for p in line["points"]))

    def test_partial_leaves_the_missing_unit_out(self):
        result = summary(partial=True)

        self.assertTrue(result["partial"])
        self.assertEqual(result["unavailable_units"], ["shard-2"])
        self.assertLess(result["total"], summary()["total"])


class Server(unittest.TestCase):
    def setUp(self):
        self.server = local.start_fake(0, "partial")
        self.base = f"http://127.0.0.1:{self.server.server_address[1]}"

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()

    def get(self, path, key=local.ANALYTICS_KEY):
        request = urllib.request.Request(self.base + path, headers={"X-Internal-Key": key})
        try:
            with urllib.request.urlopen(request, timeout=5) as response:
                return response.status, json.load(response)
        except urllib.error.HTTPError as error:
            return error.code, json.load(error)

    def test_wrong_key_is_refused(self):
        status, _ = self.get("/internal/analytics/summary", key="wrong")

        self.assertEqual(status, 401)

    def test_summary_is_partial_by_default(self):
        status, body = self.get("/internal/analytics/summary")

        self.assertEqual((status, body["partial"]), (200, True))

    def test_down_scenario_answers_503(self):
        self.get("/scenario/down")

        status, body = self.get("/internal/analytics/summary")

        self.assertEqual((status, body["error"]), (503, "dependency_unavailable"))

    def test_unknown_scenario_is_refused(self):
        status, _ = self.get("/scenario/flood")

        self.assertEqual(status, 400)


if __name__ == "__main__":
    unittest.main()
