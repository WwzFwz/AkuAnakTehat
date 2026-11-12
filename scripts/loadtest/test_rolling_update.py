import json
import unittest
from unittest import mock

from scripts.loadtest import rolling_update


class FakeTime:
    def __init__(self):
        self.now = 0.0

    def monotonic(self):
        return self.now


class FakeRollout:
    """Each rollout takes rollout_seconds of the fake clock."""

    def __init__(self, clock, rollout_seconds):
        self.clock = clock
        self.rollout_seconds = rollout_seconds
        self.image = "aggregator:old"
        self.calls = []

    def set_image(self):
        self.calls.append(("set-image", self.clock.now))
        self.image = "aggregator:new"

    def undo(self):
        self.calls.append(("undo", self.clock.now))
        self.image = "aggregator:old"

    def wait(self, timeout):
        self.calls.append(("wait", timeout))
        self.clock.now += self.rollout_seconds
        return self.rollout_seconds

    def current_image(self):
        return self.image

    def pods(self):
        return [{"name": "aggregator-a", "node": "node-b", "image": self.image, "terminating": False}]


class ImagesFromTests(unittest.TestCase):
    def test_pods_report_image_node_and_termination(self):
        output = json.dumps({"items": [
            {"metadata": {"name": "aggregator-a"},
             "spec": {"nodeName": "node-b", "containers": [{"name": "aggregator", "image": "agg:v2"}]}},
            {"metadata": {"name": "aggregator-b", "deletionTimestamp": "2026-11-16T03:00:00Z"},
             "spec": {"nodeName": "node-c", "containers": [{"name": "aggregator", "image": "agg:v1"}]}},
        ]})

        pods = rolling_update.images_from(output)

        self.assertEqual(pods, [
            {"name": "aggregator-a", "node": "node-b", "image": "agg:v2", "terminating": False},
            {"name": "aggregator-b", "node": "node-c", "image": "agg:v1", "terminating": True},
        ])


class RunRolloutsTests(unittest.TestCase):
    def test_rolls_to_the_new_image_and_back_with_the_remaining_hold_as_timeout(self):
        clock = FakeTime()
        rollout = FakeRollout(clock, rollout_seconds=70)
        records = []

        with mock.patch.object(rolling_update.time, "monotonic", clock.monotonic):
            rolling_update.run_rollouts(rollout, 300, records)

        self.assertEqual(rollout.calls, [("set-image", 0), ("wait", 300), ("undo", 70), ("wait", 230)])
        self.assertEqual([(r["action"], r["image"], r["started_at_seconds"]) for r in records],
                         [("set-image", "aggregator:new", 0), ("undo", "aggregator:old", 70)])

    def test_hold_used_up_by_the_first_rollout_stops_before_the_rollback(self):
        clock = FakeTime()
        rollout = FakeRollout(clock, rollout_seconds=130)
        records = []

        with mock.patch.object(rolling_update.time, "monotonic", clock.monotonic):
            with self.assertRaisesRegex(RuntimeError, "before the undo rollout"):
                rolling_update.run_rollouts(rollout, 120, records)

        self.assertEqual([r["action"] for r in records], ["set-image"])


class CountFailedRequestsTests(unittest.TestCase):
    def test_counts_failures_excluding_controlled_rejections(self):
        metrics = {
            "system_error_rate": {"passes": 2, "fails": 49998, "value": 0.00004},
            "controlled_429": {"count": 310},
            "successful_requests": {"count": 49998},
        }

        result = rolling_update.count_failed_requests(metrics)

        self.assertEqual(result, {"failed": 2, "checked": 50000, "controlled_429": 310, "successful": 49998})


class RestoreTests(unittest.TestCase):
    def test_original_image_is_set_again_when_the_run_stopped_on_the_new_one(self):
        rollout = FakeRollout(FakeTime(), rollout_seconds=1)
        rollout.image = "aggregator:new"

        with mock.patch.object(rolling_update.run, "kubectl") as kubectl:
            rolling_update.restore(rollout, "aggregator:old")

        kubectl.assert_called_once_with("set", "image", "deployment/aggregator", "aggregator=aggregator:old")

    def test_nothing_happens_when_the_original_image_is_back(self):
        rollout = FakeRollout(FakeTime(), rollout_seconds=1)

        with mock.patch.object(rolling_update.run, "kubectl") as kubectl:
            rolling_update.restore(rollout, "aggregator:old")

        kubectl.assert_not_called()


if __name__ == "__main__":
    unittest.main()
