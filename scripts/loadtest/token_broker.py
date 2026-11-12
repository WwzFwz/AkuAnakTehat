"""Hold one access token per client and hand it to every k6 virtual user.

k6 virtual users share no memory, and Auth Service accepts 20 token requests per
second, so 10000 users cannot each log in. The broker logs in once per client,
renews the token halfway through its lifetime, and answers GET /token/<client_id>
on 127.0.0.1. Client secrets stay in the broker and never reach k6.

Run it on its own with `python scripts/loadtest/token_broker.py`, or let run.py
start it around a k6 run.
"""
import argparse
import asyncio
import contextlib
import functools
import json
import os
from pathlib import Path
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request

ROOT = Path(__file__).resolve().parents[2]
DEFAULT_PORT = 8099
TOKEN_ATTEMPTS = 4
RETRY_PAUSE_SECONDS = 1
AUTH_TIMEOUT_SECONDS = 5
# k6 starts many virtual users at once, and the default backlog refuses most of them.
LISTEN_BACKLOG = 4096
REASONS = {200: "OK", 404: "Not Found", 502: "Bad Gateway"}


class UnknownClient(Exception):
    pass


class TokenError(Exception):
    pass


class Session:
    def __init__(self, client_id, secret):
        self.client_id = client_id
        self.secret = secret
        self.access_token = ""
        self.refresh_token = ""
        self.renew_at = 0.0
        self.expires_at = 0.0


class TokenBroker:
    """Renews tokens one at a time, so Auth Service sees one request per renewal."""

    def __init__(self, secrets, exchange, clock=time.time):
        self.sessions = {client_id: Session(client_id, secret) for client_id, secret in secrets.items()}
        self.exchange = exchange
        self.clock = clock
        self.pause = time.sleep
        self.lock = threading.Lock()
        self.counts = {"login": 0, "refresh": 0, "auth_429": 0, "renew_failed": 0}

    def current(self, client_id, stale=""):
        """Returns the session holding the current token.

        stale is a token a user saw rejected. It forces a renewal only while it is
        still the current token, so a burst of 401s renews once. When renewal fails,
        a token that has not expired is still handed out, so a short Auth Service
        failure does not fail the whole load test.
        """
        session = self.sessions.get(client_id)
        if session is None:
            raise UnknownClient(client_id)
        with self.lock:
            if self.needs_renewal(session, stale):
                self.renew_or_keep(session, stale)
            return session

    def needs_renewal(self, session, stale):
        if not session.access_token or stale == session.access_token:
            return True
        return self.clock() >= session.renew_at

    def is_usable(self, session, stale):
        return bool(session.access_token) and stale != session.access_token and self.clock() < session.expires_at

    def renew_or_keep(self, session, stale):
        try:
            self.renew(session)
        except TokenError:
            if not self.is_usable(session, stale):
                raise
            self.counts["renew_failed"] += 1

    def renew(self, session):
        if session.refresh_token:
            status, body = self.request({"grant_type": "refresh_token", "refresh_token": session.refresh_token})
            if status == 200:
                return self.store(session, body, "refresh")
            if status != 400:
                raise TokenError(f"refresh for {session.client_id} answered {status}")
        status, body = self.request({"grant_type": "client_credentials", "client_id": session.client_id,
                                     "client_secret": session.secret})
        if status != 200:
            raise TokenError(f"login for {session.client_id} answered {status}")
        return self.store(session, body, "login")

    def request(self, form):
        for _ in range(TOKEN_ATTEMPTS - 1):
            status, body = self.exchange(form)
            if status != 429:
                return status, body
            self.counts["auth_429"] += 1
            self.pause(RETRY_PAUSE_SECONDS)
        return self.exchange(form)

    def store(self, session, body, kind):
        lifetime = float(body["expires_in"])
        now = self.clock()
        session.access_token = body["access_token"]
        session.refresh_token = body["refresh_token"]
        session.renew_at = now + lifetime / 2
        session.expires_at = now + lifetime
        self.counts[kind] += 1


def auth_exchange(auth_url):
    """Returns a function that posts one token form to Auth Service."""
    endpoint = auth_url.rstrip("/") + "/oauth/token"

    def exchange(form):
        request = urllib.request.Request(endpoint, data=urllib.parse.urlencode(form).encode(),
                                         headers={"Content-Type": "application/x-www-form-urlencoded"})
        try:
            with urllib.request.urlopen(request, timeout=AUTH_TIMEOUT_SECONDS) as response:
                return response.status, json.load(response)
        except urllib.error.HTTPError as error:
            return error.code, {}
        except (urllib.error.URLError, TimeoutError) as error:
            raise TokenError(f"Auth Service unreachable: {error}") from error

    return exchange


def client_from_path(path):
    parts = urllib.parse.urlsplit(path).path.split("/")
    if len(parts) == 3 and parts[0] == "" and parts[1] == "token" and parts[2]:
        return urllib.parse.unquote(parts[2])
    return None


def respond(broker, request_line, headers):
    """Returns the status and JSON body for one request line and its headers."""
    parts = request_line.split()
    client_id = client_from_path(parts[1]) if len(parts) == 3 and parts[0] == "GET" else None
    if client_id is None:
        return 404, {"error": "not_found"}
    try:
        session = broker.current(client_id, headers.get("x-stale-token", ""))
    except UnknownClient:
        return 404, {"error": "unknown_client"}
    except TokenError as error:
        return 502, {"error": str(error)}
    return 200, {"access_token": session.access_token, "refresh_at": int(session.renew_at * 1000),
                 "expires_at": int(session.expires_at * 1000)}


def http_response(status, body):
    payload = json.dumps(body).encode()
    head = (f"HTTP/1.1 {status} {REASONS[status]}\r\nContent-Type: application/json\r\n"
            f"Content-Length: {len(payload)}\r\n\r\n")
    return head.encode() + payload


async def read_headers(reader):
    headers = {}
    while True:
        line = (await reader.readline()).decode("latin-1")
        if line in ("\r\n", "\n", ""):
            return headers
        name, _, value = line.partition(":")
        headers[name.strip().lower()] = value.strip()


async def answer(broker, reader, writer):
    """Serves requests on one keep-alive connection until the client closes it."""
    try:
        while request_line := (await reader.readline()).decode("latin-1"):
            headers = await read_headers(reader)
            # Renewal calls Auth Service and must not stall the other connections.
            status, body = await asyncio.to_thread(respond, broker, request_line, headers)
            writer.write(http_response(status, body))
            await writer.drain()
    except ConnectionError:
        pass  # k6 closes connections without notice when a run ends.
    finally:
        writer.close()


def load_secrets(path):
    clients = json.loads(Path(path).read_text(encoding="utf-8"))
    return {client["client_id"]: client["client_secret"] for client in clients}


@contextlib.contextmanager
def running(auth_url, clients_file, port=DEFAULT_PORT):
    """Serves tokens from a background thread for the duration of the block."""
    broker = TokenBroker(load_secrets(clients_file), auth_exchange(auth_url))
    loop = asyncio.new_event_loop()
    serve = asyncio.start_server(functools.partial(answer, broker), "127.0.0.1", port, backlog=LISTEN_BACKLOG)
    server = loop.run_until_complete(serve)
    thread = threading.Thread(target=loop.run_forever, daemon=True)
    thread.start()
    try:
        yield broker
    finally:
        # Closing inside the loop lets the pending accept finish before the loop stops.
        asyncio.run_coroutine_threadsafe(close(server), loop).result()
        loop.call_soon_threadsafe(loop.stop)
        thread.join()
        loop.close()


async def close(server):
    server.close()
    await asyncio.sleep(0)


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--port", type=int, default=DEFAULT_PORT)
    parser.add_argument("--auth-url", default=os.environ.get("AUTH_URL", "http://127.0.0.1:8090"))
    parser.add_argument("--clients-file", default=os.environ.get("CLIENTS_FILE", str(ROOT / "env/demo-clients.json")))
    args = parser.parse_args()
    with running(args.auth_url, args.clients_file, args.port) as broker:
        print(f"token broker on http://127.0.0.1:{args.port}", flush=True)
        try:
            while True:
                time.sleep(1)  # A bare wait cannot be interrupted with Ctrl+C on Windows.
        except KeyboardInterrupt:
            print(json.dumps(broker.counts), file=sys.stderr)


if __name__ == "__main__":
    main()
