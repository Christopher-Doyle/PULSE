# Operations runbook

This runbook covers running `pulse-server` and `pulse-agent` day to day. The
commands are shown for Windows PowerShell. On Linux and macOS, drop `.exe`
and use `export NAME=value` instead of `$env:NAME = "value"`.

## Configuration

The server reads its settings from the environment, or from a `.env` file
in the directory it starts in. `.env.example` lists every variable.

| Variable | Default | Meaning |
| --- | --- | --- |
| `APP_HOST` | `127.0.0.1` | Listen address. Any non-loopback address is refused unless TLS is configured. |
| `APP_PORT` | `4320` | Listen port. |
| `APP_TLS_CERT`, `APP_TLS_KEY` | — | PEM files. Both or neither. |
| `APP_ALLOWED_HOSTS` | — | Extra host names the dashboard may be reached by (comma-separated). |
| `DATA_DIR` | `%LOCALAPPDATA%\pulse-data` (Windows); `$XDG_DATA_HOME/pulse` or `~/.local/share/pulse` | Where the database lives. |
| `RETENTION_RAW_HOURS` | `24` | Raw samples. |
| `RETENTION_MINUTE_DAYS` | `7` | Minute buckets and service-check results. |
| `RETENTION_DAYS` | `30` | Hour buckets, resolved alerts, audit log. |
| `DISK_QUOTA_MB` | `1024` | Ingest pauses when the database reaches this size. |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |
| `APP_ENV` | `production` | `development` also accepts requests from the Vite dev server's origin (`http://localhost:4321`); use it only while working on the dashboard. `demo` is set by `pulse-server demo`. |

Retention and the quota can also be changed on the dashboard (Settings).
Values saved there take precedence over the environment.

## Starting and stopping

```powershell
.\bin\pulse-server.exe serve      # real data, pulse.db
.\bin\pulse-server.exe demo       # synthetic fleet, pulse-demo.db, read-only
```

Stop with Ctrl+C. The server finishes requests in flight, stops the
background workers and closes the database.

### First run: the setup code

Until an owner account exists, `serve` writes a one-time setup code to
`setup-code.txt` in the data directory and logs the file's path (never the
code). The dashboard asks for it when you create the owner, so reaching the
dashboard is not enough to claim the server. The file is deleted once the
owner exists.

```powershell
Get-Content "$env:LOCALAPPDATA\pulse-data\setup-code.txt"
```

On Linux and macOS the file is created with mode 0600:
`cat ~/.local/share/pulse/setup-code.txt`.

- `GET /health` answers 200 while the process is up.
- `GET /health/ready` answers 200 only when the database is reachable and
  migrated and the rollup worker has run in the last 5 minutes. Otherwise it
  answers 503, and its `checks` object names the failing part.

## Migrations

`serve` applies pending migrations on start. To apply them separately, for
example before upgrading:

```powershell
.\bin\pulse-server.exe migrate
```

Before changing an existing database, the server writes a consistent copy
next to it: `pulse.db.bak-v<old version>-<UTC time>`. Migrations only add to
the schema. To roll back, stop the server and put that copy back as
`pulse.db`.

If the database is newer than the binary, the server refuses to start. It
never downgrades a schema.

## Backup and restore

The database is a single SQLite file in WAL mode.

1. Stop the server. On a clean stop SQLite folds the write-ahead log back
   into the database file.
2. Copy `pulse.db`. If `pulse.db-wal` is still there (after a crash, say),
   copy it as well and keep the two together.
3. To restore, stop the server and put the file (or the pair) back in
   `DATA_DIR`.

Agent credentials live on each monitored computer, not in the backup. After
a restore, devices registered since the backup was taken must register
again.

## Deleting data

| What | How |
| --- | --- |
| Old data | Automatic. Every 10 minutes the server purges data past retention. |
| One device and all its data | Dashboard → device → Delete device (type the device name). Its token stops working at once. |
| One service check and its results | Dashboard → Service checks → Delete. |
| All metric data, keeping devices, rules and settings | Settings → Delete all metric data (type `PURGE`). |
| Everything | Stop the server and delete `DATA_DIR`. |

Each of these dashboard actions is written to the audit log with the
owner's correlation ID.

## Lost owner password

Run this on the server computer:

```powershell
.\bin\pulse-server.exe reset-owner --yes
```

It deletes the owner account, signs the owner out and writes a new setup
code to `setup-code.txt` in the data directory; it prints the file's path.
Devices, data and settings are kept. Open the dashboard and create the new
owner with that code. The reset is recorded in the audit log.

## Agents

```powershell
.\bin\pulse-agent.exe status      # credentials, server, token check, checks
.\bin\pulse-agent.exe run         # sample and send until Ctrl+C
```

| Symptom | Cause and fix |
| --- | --- |
| `the server rejected this agent's token` | The device's credential was replaced, or the device was deleted. If the device still exists, open it on the dashboard, choose **Re-register agent** and run the command shown (`pulse-agent register --replace ...`); it keeps the device and its history, and only a token created there works for it. If it was deleted, create a token in Settings and register it as a new device. |
| `this computer's clock is ahead of the server's` | Samples more than 2 minutes ahead are refused and dropped. Fix the clock (enable time sync) on whichever machine is wrong. |
| `delivery failed; samples stay buffered` | The server is unreachable. The agent retries with back-off and keeps up to 5,000 samples (about 40 minutes at the defaults). Past that the oldest samples are dropped, and the dashboard shows the count. |
| A service check shows `not_allowlisted` | The URL is configured on the dashboard but missing from the agent's allowlist file. Add it, one URL per line. The agent picks up the change without a restart; `pulse-agent status` shows the file's path. |
| A service check shows `blocked` | The URL resolved to an address the agent will not dial. For a service on this machine or the local network, turn on **Local network** for the check and write its allowlist line as `local <url>`; both are needed. Link-local, metadata, reserved and documentation addresses are never probed. |
| A service check shows `blocked` | The URL resolves to an address the prober refuses: loopback or private without "local" ticked, or link-local and cloud metadata always. |
| Device shows degraded | The agent reports a backlog, dropped samples or send errors. The device page shows its report. |

The agent never needs administrator rights. If it is started as
administrator anyway, it behaves exactly the same.

## Storage quota

When the database reaches the quota, ingest answers 503 with
`Retry-After`, agents keep buffering, and `/health/ready` reports it.
Ingest resumes when usage falls below 95 % of the quota. To get there
sooner, raise the quota, shorten retention or delete data.

## Troubleshooting by correlation ID

Every response carries an `X-Correlation-ID` header, and every error body
includes the same ID:

```json
{ "error": { "code": "internal", "message": "unexpected error; quote the correlation ID when reporting it", "correlation_id": "6f1c…" } }
```

The server logs one line per request with that ID. 4xx responses are
logged at `info`, 5xx at `error` together with the underlying error, and
successful requests at `debug`:

```powershell
.\bin\pulse-server.exe serve 2>&1 | Select-String "6f1c"
```

The dashboard shows the correlation ID in its error messages, and audit
entries store it too. One ID therefore links what the owner saw, the
server log line and the audit entry.

## Ports used during development

| Port | Use |
| --- | --- |
| 4320 | `pulse-server` (default) |
| 4321 | Vite dev server for the dashboard (start the server with `APP_ENV=development` so it accepts this origin) |
| 4322 | Playwright end-to-end tests and the load benchmark |
