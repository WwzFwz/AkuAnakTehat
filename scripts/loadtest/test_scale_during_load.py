import json
import unittest
from unittest import mock

from scripts.loadtest import scale_during_load as scale


class FakeTime:
    """A clock that only moves when sleep is called."""

    def __init__(self):
        self.now = 0.0

    def monotonic(self):
        return self.now

    def sleep(self, seconds):
        self.now += seconds


class FakeCluster:
    """Reaches the requested replica count after ready_delay seconds of the fake clock."""

    def __init__(self, clock, ready_delay):
        self.clock = clock
        self.ready_delay = ready_delay
        self.target = 3
        self.scaled_at = -ready_delay
        self.calls = []

    def scale(self, replicas):
        self.calls.append((self.clock.now, replicas))
        self.target = replicas
        self.scaled_at = self.clock.now

    def counts(self):
        if self.clock.now - self.scaled_at >= self.ready_delay:
            return self.target, self.target
        return self.target, 0

    def pods(self):
        return [{"name": f"aggregator-{index}", "node": "node-a", "ready": True} for index in range(self.target)]


def patched_time(clock):
    return mock.patch.multiple(scale.time, monotonic=clock.monotonic, sleep=clock.sleep)


class ParseTests(unittest.TestCase):
    def test_counts_read_replicas_and_ready(self):
        self.assertEqual(scale.parse_counts("5 3"), (5, 3))

    def test_missing_ready_count_means_zero(self):
        self.assertEqual(scale.parse_counts("2 "), (2, 0))

    def test_empty_counts_mean_zero(self):
        self.assertEqual(scale.parse_counts(""), (0, 0))

    def test_pods_report_name_node_and_readiness(self):
        output = json.dumps({"items": [
            {"metadata": {"name": "aggregator-a"}, "spec": {"nodeName": "node-b"},
             "status": {"conditions": [{"type": "Ready", "status": "True"}]}},
            {"metadata": {"name": "aggregator-b"}, "spec": {},
             "status": {"conditions": [{"type": "Ready", "status": "False"}]}},
        ]})

        pods = scale.pods_from(output)

        self.assertEqual(pods, [{"name": "aggregator-a", "node": "node-b", "ready": True},
                                {"name": "aggregator-b", "node": None, "ready": False}])

    def test_steps_are_comma_separated_replica_counts(self):
        self.assertEqual(scale.parse_steps("3, 5,2"), [3, 5, 2])

    def test_zero_replicas_are_rejected(self):
        with self.assertRaisesRegex(RuntimeError, "positive"):
            scale.parse_steps("3,0,2")


class PlanTests(unittest.TestCase):
    def test_three_steps_forty_seconds_apart_fit_a_120_second_hold(self):
        scale.check_plan([3, 5, 2], 40, 120)

    def test_last_step_starting_when_the_hold_ends_is_rejected(self):
        with self.assertRaisesRegex(RuntimeError, "do not fit in a 120s hold"):
            scale.check_plan([3, 5, 2], 60, 120)

    def test_zero_pause_is_rejected(self):
        with self.assertRaisesRegex(RuntimeError, "do not fit"):
            scale.check_plan([3, 5, 2], 0, 120)


class StepTests(unittest.TestCase):
    def test_wait_reports_seconds_until_all_replicas_are_ready(self):
        clock = FakeTime()
        cluster = FakeCluster(clock, ready_delay=7)
        cluster.scale(5)

        with patched_time(clock):
            ready_after = scale.wait_for(cluster, 5, timeout=40)

        self.assertEqual(ready_after, 7)

    def test_wait_gives_up_after_the_timeout(self):
        clock = FakeTime()
        cluster = FakeCluster(clock, ready_delay=100)
        cluster.scale(5)

        with patched_time(clock):
            ready_after = scale.wait_for(cluster, 5, timeout=40)

        self.assertIsNone(ready_after)

    def test_steps_start_on_a_fixed_schedule_whatever_the_ready_time(self):
        clock = FakeTime()
        cluster = FakeCluster(clock, ready_delay=12)

        with patched_time(clock):
            records = scale.run_scale_steps([3, 5, 2], 40, cluster)

        self.assertEqual(cluster.calls, [(0, 3), (40, 5), (80, 2)])
        self.assertEqual([r["started_at_seconds"] for r in records], [0, 40, 80])
        self.assertEqual([r["ready_after_seconds"] for r in records], [12, 12, 12])

    def test_step_records_the_pods_after_scaling(self):
        clock = FakeTime()
        cluster = FakeCluster(clock, ready_delay=1)

        with patched_time(clock):
            records = scale.run_scale_steps([5], 40, cluster)

        self.assertEqual(len(records[0]["pods"]), 5)

    def test_step_that_never_becomes_ready_is_recorded_and_the_next_still_runs(self):
        clock = FakeTime()
        cluster = FakeCluster(clock, ready_delay=50)

        with patched_time(clock):
            records = scale.run_scale_steps([5, 2], 40, cluster)

        self.assertEqual([r["ready_after_seconds"] for r in records], [None, None])
        self.assertEqual(cluster.calls, [(0, 5), (40, 2)])


if __name__ == "__main__":
    unittest.main()
