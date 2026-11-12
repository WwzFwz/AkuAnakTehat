# field-cli

`field-cli` is a standalone Go CLI for Tim Lapangan. It communicates only with
`auth-service` and `client-api`; it does not import service modules or access a
database.

## Build

From this directory:

```powershell
go test ./...
go build -o field-cli.exe ./cmd/field-cli
```

## Configuration

Credentials should be supplied through environment variables and are never
written to stdout or logs:

```powershell
$env:FIELD_CLI_CLIENT_ID = "field-team"
$env:FIELD_CLI_CLIENT_SECRET = "<local secret>"
$env:FIELD_CLI_AUTH_URL = "http://127.0.0.1:8090"
$env:FIELD_CLI_API_URL = "http://127.0.0.1:8080"
```

`FIELD_CLI_CLIENT_SECRET` may be replaced by `--client-secret` for local
one-off use. The CLI refreshes access tokens serially because refresh-token
rotation invalidates the previous token. A single retry is made after a `401`.

## Commands

```powershell
./field-cli.exe list --type VOLCANIC --limit 20
./field-cli.exe list --cursor <opaque-cursor>
./field-cli.exe list --raw
./field-cli.exe list --raw --limit 1 --watch 65s --count 2
./field-cli.exe get <hazard-id>
./field-cli.exe get <hazard-id> --raw
```

Responses are printed as indented JSON. Service error codes are reported
without including response bodies, access tokens, or client secrets.

`--watch` with `--count` keeps a single process and token session alive. The
65-second example crosses the default 60-second access-token TTL and refreshes
before the next read. Each output is one JSON document. This is a finite demo
session; the CLI does not persist tokens on disk between invocations.

## Field reports

```powershell
./field-cli.exe report --category damage --area Palu --lat -0.8917 --lon 119.8707 --description "Jembatan utama retak"
./field-cli.exe resend
```

`report` makes the `report_id` first and writes the report to the spool
(`FIELD_CLI_SPOOL_DIR`, by default `field-cli/reports` under the user config
directory) before sending it, as `docs/api/field-reports.md` requires. A 202 marks
the report accepted. A 503, a 429, or a lost connection leaves it pending, and
`resend` later sends every pending report again with the same `report_id`, so the
Aggregator stores it once. `observed_at` defaults to the current time.

## Alerts

```powershell
./field-cli.exe alerts --device-id cli-posko-1 --receipts-file receipts.jsonl
```

`alerts` keeps `GET /v1/alerts/stream` open until Ctrl+C and prints each alert once
as a JSON line, even when the Notifier resends it. Every delivery is confirmed with
`POST /v1/alerts/{alert_id}/receipt`, because the Notifier resends an alert until a
receipt is recorded. A stream that closes, or stays silent for 45 seconds although
the Notifier pings every 15, is reopened after 1 to 30 seconds. A 401 fetches a new
token first. `--receipts-file` appends one JSON line per receipt, which the game day
reconciliation reads. The token needs the `alert:read` scope of `field-team`.

The module participates in root `go.work` and `make check`. Redirects are refused
for both auth and API requests. Environment credentials are resolved after flag
parsing so `--help` cannot print the secret as a default flag value.
