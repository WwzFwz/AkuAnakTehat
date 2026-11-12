import unittest

from scripts.loadtest import throughput_ratio


def summary(per_second, error_rate=0.0):
    return {"successful_per_second": per_second, "successful_requests": int(per_second * 60),
            "system_error_rate": error_rate, "controlled_429": 0, "p95_ms": 40.0}


class SummarizeTests(unittest.TestCase):
    def test_summary_reads_rate_errors_rejections_and_p95(self):
        metrics = {
            "successful_requests": {"count": 61234, "rate": 1020.5666},
            "system_error_rate": {"passes": 3, "fails": 61231, "value": 0.000049},
            "controlled_429": {"count": 7, "rate": 0.1},
            "business_latency": {"p(95)": 87.25, "avg": 30.0},
        }

        result = throughput_ratio.summarize(metrics)

        self.assertEqual(result, {"successful_per_second": 1020.57, "successful_requests": 61234,
                                  "system_error_rate": 0.000049, "controlled_429": 7, "p95_ms": 87.25})

    def test_run_without_any_200_has_no_p95(self):
        metrics = {
            "successful_requests": {"count": 0, "rate": 0},
            "system_error_rate": {"value": 1.0},
        }

        result = throughput_ratio.summarize(metrics)

        self.assertIsNone(result["p95_ms"])
        self.assertEqual(result["controlled_429"], 0)


class RatioReportTests(unittest.TestCase):
    def test_three_instances_at_twice_the_rate_pass(self):
        report = throughput_ratio.ratio_report(summary(500), summary(1000))

        self.assertEqual(report["ratio"], 2.0)
        self.assertTrue(report["passes"])

    def test_ratio_below_two_fails(self):
        report = throughput_ratio.ratio_report(summary(500), summary(990))

        self.assertEqual(report["ratio"], 1.98)
        self.assertFalse(report["passes"])

    def test_errors_at_one_percent_fail_even_with_a_high_ratio(self):
        report = throughput_ratio.ratio_report(summary(500), summary(1500, error_rate=0.01))

        self.assertEqual(report["ratio"], 3.0)
        self.assertFalse(report["passes"])

    def test_single_run_without_successes_has_no_ratio(self):
        report = throughput_ratio.ratio_report(summary(0), summary(1000))

        self.assertIsNone(report["ratio"])
        self.assertFalse(report["passes"])


class PreviousValuesTests(unittest.TestCase):
    def test_variable_the_deployment_does_not_set_is_none(self):
        listing = "# deployments/client-api, container client-api\nRATE_LIMIT_RPS=100\nHTTP_ADDR=:8080\n"

        previous = throughput_ratio.previous_values(listing, ("RATE_LIMIT_RPS", "RATE_LIMIT_BURST"))

        self.assertEqual(previous, {"RATE_LIMIT_RPS": "100", "RATE_LIMIT_BURST": None})


if __name__ == "__main__":
    unittest.main()
