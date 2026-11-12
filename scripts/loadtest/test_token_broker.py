import unittest

from scripts.loadtest import token_broker


class FakeAuth:
    """Answers token forms from a queue and remembers every form it received."""

    def __init__(self, *answers):
        self.answers = list(answers)
        self.forms = []

    def __call__(self, form):
        self.forms.append(form)
        return self.answers.pop(0)


class FakeClock:
    def __init__(self, now):
        self.now = now

    def __call__(self):
        return self.now


def granted(access, refresh):
    return 200, {"access_token": access, "refresh_token": refresh, "expires_in": 60}


def broker_with(auth, clock):
    broker = token_broker.TokenBroker({"field-team": "secret-1"}, auth, clock)
    broker.pause = lambda seconds: None
    return broker


class TokenBrokerTests(unittest.TestCase):
    def test_first_request_logs_in_with_client_credentials(self):
        auth = FakeAuth(granted("access-1", "refresh-1"))
        broker = broker_with(auth, FakeClock(1000.0))

        session = broker.current("field-team")

        self.assertEqual(session.access_token, "access-1")
        self.assertEqual((session.renew_at, session.expires_at), (1030.0, 1060.0))
        self.assertEqual(auth.forms, [{"grant_type": "client_credentials", "client_id": "field-team",
                                       "client_secret": "secret-1"}])

    def test_many_users_before_the_renewal_point_share_one_login(self):
        auth = FakeAuth(granted("access-1", "refresh-1"))
        clock = FakeClock(1000.0)
        broker = broker_with(auth, clock)
        broker.current("field-team")
        clock.now = 1029.0

        tokens = {broker.current("field-team").access_token for _ in range(100)}

        self.assertEqual(tokens, {"access-1"})
        self.assertEqual(len(auth.forms), 1)

    def test_renewal_point_refreshes_with_the_refresh_token(self):
        auth = FakeAuth(granted("access-1", "refresh-1"), granted("access-2", "refresh-2"))
        clock = FakeClock(1000.0)
        broker = broker_with(auth, clock)
        broker.current("field-team")
        clock.now = 1030.0

        session = broker.current("field-team")

        self.assertEqual(session.access_token, "access-2")
        self.assertEqual(session.renew_at, 1060.0)
        self.assertEqual(auth.forms[1], {"grant_type": "refresh_token", "refresh_token": "refresh-1"})

    def test_rejected_refresh_falls_back_to_login(self):
        auth = FakeAuth(granted("access-1", "refresh-1"), (400, {}), granted("access-2", "refresh-2"))
        clock = FakeClock(1000.0)
        broker = broker_with(auth, clock)
        broker.current("field-team")
        clock.now = 1050.0

        session = broker.current("field-team")

        self.assertEqual(session.access_token, "access-2")
        self.assertEqual(auth.forms[2]["grant_type"], "client_credentials")
        self.assertEqual(broker.counts, {"login": 2, "refresh": 0, "auth_429": 0, "renew_failed": 0})

    def test_failed_renewal_keeps_handing_out_an_unexpired_token(self):
        auth = FakeAuth(granted("access-1", "refresh-1"), (500, {}))
        clock = FakeClock(1000.0)
        broker = broker_with(auth, clock)
        broker.current("field-team")
        clock.now = 1040.0

        session = broker.current("field-team")

        self.assertEqual(session.access_token, "access-1")
        self.assertEqual(broker.counts["renew_failed"], 1)

    def test_failed_renewal_after_expiry_raises(self):
        auth = FakeAuth(granted("access-1", "refresh-1"), (500, {}))
        clock = FakeClock(1000.0)
        broker = broker_with(auth, clock)
        broker.current("field-team")
        clock.now = 1060.0

        with self.assertRaises(token_broker.TokenError):
            broker.current("field-team")

    def test_failed_renewal_of_a_rejected_token_raises(self):
        auth = FakeAuth(granted("access-1", "refresh-1"), (500, {}))
        broker = broker_with(auth, FakeClock(1000.0))
        broker.current("field-team")

        with self.assertRaises(token_broker.TokenError):
            broker.current("field-team", stale="access-1")

    def test_stale_current_token_forces_one_renewal(self):
        auth = FakeAuth(granted("access-1", "refresh-1"), granted("access-2", "refresh-2"))
        broker = broker_with(auth, FakeClock(1000.0))
        broker.current("field-team")

        first = broker.current("field-team", stale="access-1").access_token
        second = broker.current("field-team", stale="access-1").access_token

        self.assertEqual((first, second), ("access-2", "access-2"))
        self.assertEqual(len(auth.forms), 2)

    def test_auth_throttling_is_retried_and_counted(self):
        auth = FakeAuth((429, {}), (429, {}), granted("access-1", "refresh-1"))
        broker = broker_with(auth, FakeClock(1000.0))

        session = broker.current("field-team")

        self.assertEqual(session.access_token, "access-1")
        self.assertEqual(broker.counts["auth_429"], 2)

    def test_login_still_throttled_after_four_attempts_raises(self):
        auth = FakeAuth((429, {}), (429, {}), (429, {}), (429, {}))
        broker = broker_with(auth, FakeClock(1000.0))

        with self.assertRaises(token_broker.TokenError):
            broker.current("field-team")

        self.assertEqual(len(auth.forms), 4)

    def test_unknown_client_raises_without_calling_auth(self):
        auth = FakeAuth()
        broker = broker_with(auth, FakeClock(1000.0))

        with self.assertRaises(token_broker.UnknownClient):
            broker.current("media")

        self.assertEqual(auth.forms, [])


class RespondTests(unittest.TestCase):
    def test_token_request_answers_token_and_times_in_milliseconds(self):
        broker = broker_with(FakeAuth(granted("access-1", "refresh-1")), FakeClock(1000.0))

        status, body = token_broker.respond(broker, "GET /token/field-team HTTP/1.1\r\n", {})

        self.assertEqual(status, 200)
        self.assertEqual(body, {"access_token": "access-1", "refresh_at": 1030000, "expires_at": 1060000})

    def test_stale_token_header_is_passed_to_the_broker(self):
        auth = FakeAuth(granted("access-1", "refresh-1"), granted("access-2", "refresh-2"))
        broker = broker_with(auth, FakeClock(1000.0))
        broker.current("field-team")

        _, body = token_broker.respond(broker, "GET /token/field-team HTTP/1.1", {"x-stale-token": "access-1"})

        self.assertEqual(body["access_token"], "access-2")

    def test_unknown_client_answers_404(self):
        broker = broker_with(FakeAuth(), FakeClock(1000.0))

        status, _ = token_broker.respond(broker, "GET /token/media HTTP/1.1", {})

        self.assertEqual(status, 404)

    def test_other_methods_answer_404(self):
        broker = broker_with(FakeAuth(), FakeClock(1000.0))

        status, _ = token_broker.respond(broker, "POST /token/field-team HTTP/1.1", {})

        self.assertEqual(status, 404)

    def test_failed_login_answers_502(self):
        broker = broker_with(FakeAuth((401, {})), FakeClock(1000.0))

        status, body = token_broker.respond(broker, "GET /token/field-team HTTP/1.1", {})

        self.assertEqual(status, 502)
        self.assertEqual(body, {"error": "login for field-team answered 401"})


class ClientFromPathTests(unittest.TestCase):
    def test_token_path_names_the_client(self):
        self.assertEqual(token_broker.client_from_path("/token/field-team"), "field-team")

    def test_query_string_is_ignored(self):
        self.assertEqual(token_broker.client_from_path("/token/bnpb-ops?x=1"), "bnpb-ops")

    def test_other_paths_name_no_client(self):
        for path in ("/", "/token", "/token/", "/token/a/b", "/other/field-team"):
            with self.subTest(path=path):
                self.assertIsNone(token_broker.client_from_path(path))


if __name__ == "__main__":
    unittest.main()
