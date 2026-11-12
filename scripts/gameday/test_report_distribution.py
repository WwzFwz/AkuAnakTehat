import unittest

from scripts.gameday import report_distribution as d

COUNTS = {"pg-shard-1": {"BMKG": 30}, "pg-shard-2": {"BMKG": 25, "PVMBG": 5}, "pg-shard-3": {"BMKG": 40}}
PLACEMENTS = {"pg-shard-1": ["node-a", "node-b"], "pg-shard-2": ["node-b", "node-c"], "pg-shard-3": ["node-a", "node-c"]}


class DistributionTest(unittest.TestCase):
    def test_each_node_holds_the_rows_of_its_two_shards(self):
        report = d.distribution(COUNTS, PLACEMENTS)

        self.assertEqual(report["total_rows"], 100)
        self.assertEqual(report["per_node"]["node-a"]["rows"], 70)
        self.assertEqual(report["per_node"]["node-b"]["rows"], 60)
        self.assertEqual(report["per_node"]["node-c"]["share"], 0.7)
        self.assertEqual(report["nodes_holding_everything"], [])

    def test_a_node_with_every_shard_is_flagged(self):
        placements = dict(PLACEMENTS, **{"pg-shard-2": ["node-a", "node-b"]})

        report = d.distribution(COUNTS, placements)

        self.assertEqual(report["nodes_holding_everything"], ["node-a"])

    def test_empty_shards_give_no_share_and_no_flag(self):
        report = d.distribution({s: {} for s in PLACEMENTS}, PLACEMENTS)

        self.assertEqual(report["total_rows"], 0)
        self.assertEqual(report["per_node"]["node-a"]["share"], 0.0)
        self.assertEqual(report["nodes_holding_everything"], [])


if __name__ == "__main__":
    unittest.main()
