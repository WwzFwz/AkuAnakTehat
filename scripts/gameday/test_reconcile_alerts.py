import json
import os
import tempfile
import unittest

from scripts.gameday import reconcile_alerts as r


def alert(alert_id, path="critical", receipts=1, received="2026-11-14T00:00:00Z", first="2026-11-14T00:00:02Z"):
    return {"alert_id": alert_id, "path": path, "receipts": receipts, "received_at": received,
            "first_receipt_at": first if receipts else None}


class ReconcileTest(unittest.TestCase):
    def test_only_critical_alerts_are_reconciled(self):
        events = r.load_critical_events([alert(1), alert(2, path="regular")])

        self.assertEqual([e["alert_id"] for e in events], [1])

    def test_alert_without_any_receipt_is_missing(self):
        events = [alert(1), alert(2, receipts=0)]

        self.assertEqual(r.find_missing_receipts(events), [2])

    def test_alert_this_device_never_confirmed_is_missing(self):
        events = [alert(1), alert(2)]

        self.assertEqual(r.find_missing_receipts(events, device_receipts={1}), [2])

    def test_summary_measures_delivery_against_the_slo(self):
        events = [alert(1, first="2026-11-14T00:00:02Z"), alert(2, first="2026-11-14T00:00:07Z")]

        summary = r.summarize(events)

        self.assertEqual(summary["confirmed"], 2)
        self.assertEqual(summary["within_slo"], 1)
        self.assertEqual(summary["max_seconds"], 7.0)
        self.assertEqual(summary["p95_seconds"], 7.0)

    def test_receipts_file_lines_are_read_by_alert_id(self):
        with tempfile.TemporaryDirectory() as folder:
            path = os.path.join(folder, "receipts.jsonl")
            with open(path, "w", encoding="utf-8") as out:
                out.write(json.dumps({"alert_id": 17, "device_id": "cli-1"}) + "\n\n")
                out.write(json.dumps({"alert_id": 18, "device_id": "cli-1"}) + "\n")

            self.assertEqual(r.load_receipts(path), {17, 18})

    def test_percentile_of_nothing_is_none(self):
        self.assertIsNone(r.percentile([], 0.95))


if __name__ == "__main__":
    unittest.main()
