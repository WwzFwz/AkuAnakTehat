import os
from pathlib import Path
import unittest
from unittest import mock

from scripts.loadtest import run


class RunnerConfigurationTests(unittest.TestCase):
    def test_scenario_overrides_are_allowlisted(self):
        with mock.patch.dict(
            os.environ,
            {
                "VUS": "2",
                "DURATION": "5s",
                "SLEEP": "0",
                "CLIENT_SECRET": "must-not-be-forwarded",
                "K6_RUNNER_TIMEOUT": "2m",
            },
            clear=True,
        ):
            self.assertEqual(
                run.scenario_overrides(),
                {"VUS": "2", "DURATION": "5s", "SLEEP": "0"},
            )

    def test_duration_argument_overrides_environment(self):
        with mock.patch.dict(os.environ, {"DURATION": "60s"}, clear=True):
            self.assertEqual(run.scenario_overrides("5s")["DURATION"], "5s")

    def test_k6_environment_applies_overrides_after_the_process_environment(self):
        with mock.patch.dict(os.environ, {"API_URL": "http://10.0.0.5:30080/", "DURATION": "90s"}, clear=True):
            environment = run.k6_environment({"DURATION": "5s", "VUS": "2"})

        self.assertEqual(environment["DURATION"], "5s")
        self.assertEqual(environment["VUS"], "2")
        self.assertEqual(environment["API_URL"], "http://10.0.0.5:30080")
        self.assertEqual(environment["PVMBG_URL"], "http://127.0.0.1:18082")

    def test_k6_environment_carries_no_client_secret_file(self):
        with mock.patch.dict(os.environ, {"API_URL": "http://10.0.0.5:30080"}, clear=True):
            environment = run.k6_environment({})

        self.assertNotIn("CLIENTS_FILE", environment)

    def test_missing_api_url_is_rejected(self):
        with mock.patch.dict(os.environ, {}, clear=True):
            with self.assertRaisesRegex(RuntimeError, "API_URL"):
                run.api_url()


class ConnectionCountTests(unittest.TestCase):
    def test_windows_netstat_counts_connections_to_the_entry_point(self):
        output = (
            "Active Connections\n\n"
            "  Proto  Local Address          Foreign Address        State\n"
            "  TCP    192.168.56.1:50001     192.168.56.11:30080    ESTABLISHED\n"
            "  TCP    192.168.56.1:50002     192.168.56.11:30080    ESTABLISHED\n"
            "  TCP    192.168.56.1:50003     192.168.56.11:30080    TIME_WAIT\n"
            "  TCP    192.168.56.1:50004     192.168.56.12:30080    ESTABLISHED\n"
            "  TCP    127.0.0.1:50005        127.0.0.1:8099         ESTABLISHED\n"
        )

        self.assertEqual(run.count_established(output, ("192.168.56.11", 30080)), 2)

    def test_linux_netstat_counts_connections_to_the_entry_point(self):
        output = (
            "tcp        0      0 10.0.0.2:41000          10.0.0.11:30080         ESTABLISHED\n"
            "tcp        0      0 10.0.0.2:41001          10.0.0.11:300800        ESTABLISHED\n"
            "tcp6       0      0 10.0.0.2:41002          10.0.0.11:30080         CLOSE_WAIT\n"
        )

        self.assertEqual(run.count_established(output, ("10.0.0.11", 30080)), 1)

    def test_macos_netstat_writes_the_port_after_a_dot(self):
        output = "tcp4       0      0  10.0.0.2.41000         10.0.0.11.30080        ESTABLISHED\n"

        self.assertEqual(run.count_established(output, ("10.0.0.11", 30080)), 1)

    def test_longest_connected_stretch_restarts_after_a_drop(self):
        samples = [
            {"elapsed_seconds": 0, "established_api_connections": 60},
            {"elapsed_seconds": 30, "established_api_connections": 60},
            {"elapsed_seconds": 31, "established_api_connections": 10},
            {"elapsed_seconds": 32, "established_api_connections": 55},
            {"elapsed_seconds": 72, "established_api_connections": 50},
        ]

        self.assertEqual(run.longest_connected(samples, 50), 40)

    def test_short_stretch_fails_the_connection_check(self):
        samples = [{"elapsed_seconds": 0, "established_api_connections": 80},
                   {"elapsed_seconds": 59, "established_api_connections": 80}]

        with self.assertRaisesRegex(RuntimeError, "sustained only 59.00s"):
            run.check_connections(samples)


class KubectlEnvTests(unittest.TestCase):
    def test_env_values_reads_only_the_named_variables(self):
        listing = "# deployments/pvmbg-mock, container pvmbg-mock\nHTTP_ADDR=:8082\nPVMBG_DELAY_MIN=500ms\n" \
                  "PVMBG_DELAY_MAX=3s\n"

        values = run.env_values(listing, ("PVMBG_DELAY_MIN", "PVMBG_DELAY_MAX"))

        self.assertEqual(values, {"PVMBG_DELAY_MIN": "500ms", "PVMBG_DELAY_MAX": "3s"})


class RunnerTimeoutTests(unittest.TestCase):
    def test_short_explicit_timeout_is_rejected(self):
        for timeout in ("1s", "5m", "359s"):
            with self.subTest(timeout=timeout), mock.patch.dict(
                os.environ, {"DURATION": "5m", "K6_RUNNER_TIMEOUT": timeout}, clear=True
            ):
                with self.assertRaisesRegex(RuntimeError, "at least 420s"):
                    run.runner_timeout("sustained")

    def test_explicit_timeout_accepts_duration_plus_margin(self):
        with mock.patch.dict(os.environ, {"DURATION": "5m", "K6_RUNNER_TIMEOUT": "7m"}, clear=True):
            self.assertEqual(run.runner_timeout("sustained"), 420)

    def test_duration_argument_controls_deadline(self):
        with mock.patch.dict(os.environ, {"DURATION": "5s"}, clear=True):
            self.assertEqual(run.runner_timeout("sustained", duration="10m"), 720)

    def test_outage_deadline_includes_recovery_offset_and_margin(self):
        with mock.patch.dict(os.environ, {"K6_RUNNER_TIMEOUT": "111s"}, clear=True):
            with self.assertRaisesRegex(RuntimeError, "at least 112s"):
                run.runner_timeout("outage")

    def test_explicit_timeout_does_not_bypass_invalid_outage_duration(self):
        with mock.patch.dict(
            os.environ, {"K6_RUNNER_TIMEOUT": "15m", "OUTAGE_SECONDS": "bad"}, clear=True
        ):
            with self.assertRaisesRegex(RuntimeError, "OUTAGE_SECONDS"):
                run.runner_timeout("outage")

    def test_non_finite_duration_is_rejected(self):
        with self.assertRaisesRegex(RuntimeError, "invalid duration"):
            run.parse_duration("9" * 400 + "h")

    def test_parse_k6_duration(self):
        self.assertEqual(run.parse_duration("1m30s"), 90)
        self.assertEqual(run.parse_duration("500ms"), 0.5)

    def test_default_timeout_preserves_existing_minimum(self):
        with mock.patch.dict(os.environ, {}, clear=True):
            self.assertEqual(run.runner_timeout("sustained"), 240)

    def test_timeout_grows_with_duration_override(self):
        with mock.patch.dict(os.environ, {"DURATION": "5m"}, clear=True):
            self.assertEqual(run.runner_timeout("sustained"), 420)

    def test_sustained_deadline_includes_the_ramp(self):
        with mock.patch.dict(os.environ, {"RAMP": "2m", "DURATION": "2m"}, clear=True):
            self.assertEqual(run.runner_timeout("sustained"), 300)

    def test_ramp_does_not_change_other_scenarios(self):
        with mock.patch.dict(os.environ, {"RAMP": "10m", "DURATION": "5m"}, clear=True):
            self.assertEqual(run.runner_timeout("seismic-only"), 360)

    def test_timeout_grows_for_long_outage(self):
        with mock.patch.dict(
            os.environ,
            {"OUTAGE_SECONDS": "600", "RECOVERY_SECONDS": "30"},
            clear=True,
        ):
            self.assertEqual(run.runner_timeout("outage"), 692)

    def test_explicit_timeout_override(self):
        with mock.patch.dict(os.environ, {"K6_RUNNER_TIMEOUT": "15m"}, clear=True):
            self.assertEqual(run.runner_timeout("outage"), 900)

    def test_invalid_numeric_outage_override_is_rejected(self):
        with mock.patch.dict(os.environ, {"OUTAGE_SECONDS": "not-a-number"}, clear=True):
            with self.assertRaisesRegex(RuntimeError, "OUTAGE_SECONDS"):
                run.runner_timeout("outage")


class RunnerExecutionTests(unittest.TestCase):
    def test_long_duration_argument_does_not_stop_at_old_deadline(self):
        # Simulate a process still running at 300s, then completing successfully.
        with mock.patch.dict(os.environ, {"DURATION": "5s", "API_URL": "http://10.0.0.5:30080"}, clear=True), \
                mock.patch.object(run.subprocess, "Popen") as popen, \
                mock.patch.object(run.time, "monotonic", side_effect=[0, 300]), \
                mock.patch.object(run.time, "sleep"), \
                mock.patch.object(Path, "open", mock.mock_open()), \
                mock.patch.object(Path, "read_text", return_value='{"metrics": {}}'), \
                mock.patch("builtins.print"):
            popen.return_value.poll.side_effect = [None, 0, 0]
            popen.return_value.returncode = 0
            run.run("sustained", duration="10m")
            self.assertEqual(popen.call_args.kwargs["env"]["DURATION"], "10m")
            popen.return_value.terminate.assert_not_called()

    def test_invalid_deadline_fails_before_starting_process(self):
        with mock.patch.dict(os.environ, {"K6_RUNNER_TIMEOUT": "1s"}, clear=True), \
                mock.patch.object(run.subprocess, "Popen") as popen, \
                mock.patch.object(Path, "open") as open_file:
            with self.assertRaisesRegex(RuntimeError, "K6_RUNNER_TIMEOUT"):
                run.run("sustained", duration="10m")
            popen.assert_not_called()
            open_file.assert_not_called()

    def test_main_validates_all_scenarios_before_side_effects(self):
        # 120s fits seismic but cannot cover sustained's 60s ramp, 120s hold, and 60s margin.
        with mock.patch.dict(os.environ, {"K6_RUNNER_TIMEOUT": "120s", "API_URL": "http://10.0.0.5:30080"},
                             clear=True), \
                mock.patch.object(run.sys, "argv", ["run.py"]), \
                mock.patch.object(run.subprocess, "run") as process, \
                mock.patch.object(Path, "mkdir") as mkdir:
            with self.assertRaisesRegex(RuntimeError, "sustained.*at least 240s"):
                run.main()
            process.assert_not_called()
            mkdir.assert_not_called()

    def test_main_rejects_a_missing_entry_point_before_side_effects(self):
        with mock.patch.dict(os.environ, {}, clear=True), \
                mock.patch.object(run.sys, "argv", ["run.py"]), \
                mock.patch.object(run.subprocess, "run") as process, \
                mock.patch.object(Path, "mkdir") as mkdir:
            with self.assertRaisesRegex(RuntimeError, "API_URL"):
                run.main()
            process.assert_not_called()
            mkdir.assert_not_called()


if __name__ == "__main__":
    unittest.main()
