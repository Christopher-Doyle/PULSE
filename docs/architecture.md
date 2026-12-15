# Architecture

PULSE has three parts: an agent that samples a computer, a server that
validates and stores what agents send, and a dashboard the server delivers
to one owner. Everything runs on machines the owner controls. Nothing calls
out to a third-party service.

```mermaid
flowchart LR
    subgraph Host["Monitored computer"]
        C[Collector<br/>CPU · memory · disk] --> B[(Ring buffer<br/>5,000 samples)]
        P[Service-check prober<br/>allowlisted URLs only] --> BC[(Check buffer<br/>500 results)]
    end
    B -->|"POST /api/v1/ingest<br/>bearer token, ≤100 samples"| I
    BC --> I
    subgraph Server["pulse-server (127.0.0.1:4320)"]
        I[Ingest<br/>validate · dedupe · rate limit] --> S[(SQLite<br/>raw · minute · hour)]
        I --> A[Alert evaluator<br/>hysteresis state machine]
        I --> T[Liveness tracker]
        A --> S
        A --> H[SSE hub<br/>cursor replay]
        T --> H
        I --> H
        W[Maintenance worker<br/>rollups · retention · quota] --> S
        Q[Query · export · settings API] --> S
    end
    H -->|"GET /api/v1/live"| D[React dashboard]
    Q --> D
```

## Components

### Agent (`cmd/agent`, `internal/agent`, `internal/collector`, `internal/health`)

- **Collector.** Every sample period (5 s by default, set by the server) it
  reads CPU utilisation, memory use and disk use of one volume through
  gopsutil, and nothing else. [data-collection.md](data-collection.md) lists
  every metric and every exclusion. A test (`cmd/agent/boundary_test.go`)
  fails the build if the agent links process, network-connection, host or
  sensor inspection, or any code that runs commands or listens on a port.
- **Buffer.** Samples go into a fixed-size ring (5,000 samples, about
  40 minutes at the defaults). When it is full the oldest samples are
  dropped and counted; the count is reported to the server.
- **Sender.** Every 10 s, or when 100 samples are waiting, the agent sends
  a batch with a fresh batch ID. A batch is removed from the buffer only
  after the server accepts it. A retry reuses the batch ID, and every sample
  carries a sequence number, so a batch that arrived but whose reply was lost
  is not stored twice. Failures back off exponentially with jitter
  (1 s to 60 s) and honour `Retry-After`.
- **Service checks.** The server tells each agent which URLs to probe. The
  agent probes a URL only if it is also in its local allowlist file, so the
  dashboard alone cannot make an agent request anything. Probes resolve and
  check the address at connect time, refuse link-local and cloud-metadata
  addresses always, and refuse loopback and private ranges unless the check
  is marked local. Results ride along in the same batches as samples.
- **Settings.** The ingest reply carries a version of the agent's settings.
  When it changes, the agent re-reads them (sample period, checks, the
  server clock) before its next batch.

The agent runs as the signed-in user and needs no administrator rights. It
opens no listening socket and has no command channel: the server can change
how often it samples and which allowlisted URLs it checks, nothing more.

### Server (`cmd/server`, `internal/app` and the packages below)

| Package | Responsibility |
| --- | --- |
| `config` | Reads `APP_*`, `DATA_DIR`, retention and quota settings from the environment or `.env`. Refuses to listen on a non-loopback address without TLS. |
| `server`, `httpx` | Routes, middleware and JSON handling. Request order: correlation ID → Host allowlist → security headers → Origin check → route → session and CSRF (`authed`). |
| `auth` | Owner setup with a one-time setup code and login (Argon2id), sessions (random 256-bit IDs, stored hashed, seven-day maximum), CSRF tokens, per-address rate limits on setup, login and demo sessions, read-only demo sessions. |
| `ingest` | Agent registration (single-use registration tokens; re-registration only with a token bound to the device), bearer-token authentication, batch validation against the metric allowlist, per-device rate limits, the disk quota gate, and idempotent storage. Observers (alerts, liveness) see each accepted batch. |
| `store` | SQLite access: one writer connection and a small pool of read-only connections, WAL journal, embedded migrations. |
| `alerts` | Threshold rules evaluated as a pure state machine per (rule, device): pending → firing → resolved, with a clear threshold (hysteresis), a clear duration and a cooldown. Replayed or out-of-order samples cannot move it twice. |
| `liveness`, `stream` | Device status (starting, healthy, degraded, offline). A device is offline after 3 × sample period + 15 s without data. The SSE hub fans events out to dashboards. |
| `maintenance` | Every minute: rolls raw samples up into minute and hour buckets, purges data past retention every 10 minutes, and closes or reopens the ingest quota gate. |
| `series` | Marks gaps in a series so charts break the line instead of drawing across missing data. |
| `demo` | The synthetic fleet: seeds history, then feeds live synthetic batches through the same ingest path as real agents. |
| `webui` | The built dashboard, embedded in the server binary. |

### Dashboard (`web/`)

A React single-page app served by the server itself. Screens: Fleet overview,
Device detail, Alert centre, Service checks, Explorer (charts and CSV
export) and Settings. It loads a snapshot over the REST API, then applies
live events from `GET /api/v1/live`. Fonts and assets are bundled. The app
makes no request to any other origin.

## Data flow of one sample

1. The collector reads CPU utilisation at `t` and appends
   `{name, value, unit, observed_at: t, seq}` to the ring buffer.
2. The sender posts a batch to `/api/v1/ingest` with the device's bearer
   token.
3. The server authenticates the token (only its SHA-256 hash is stored),
   checks the per-device rate limit and the quota gate, and validates the
   batch:
   - metric names from the allowlist, units that match;
   - finite values;
   - no timestamp more than 2 minutes ahead or older than retention;
   - at most 100 samples and 256 KiB.
4. Samples are inserted in one transaction. The primary key
   `(device_id, metric, observed_at, seq)` makes a resent batch a no-op.
5. Observers run:
   - the liveness tracker updates the device's status and last-seen time;
   - the alert evaluator steps every matching rule.

   Each of them publishes events (`samples`, `device.status`,
   `alert.transition`, `health.check`) to the hub.
6. Each connected dashboard receives the events. An event ID is
   `<epoch>-<seq>`. A dashboard that reconnects sends its last ID: if the hub
   still holds the events after it, they are replayed. Otherwise the hub
   sends `resync` and the dashboard reloads its snapshot. After a server
   restart the epoch changes, so a dashboard never mixes two runs' events.
7. Within a minute, the maintenance worker folds the sample into minute and
   hour rollups. Queries pick raw, minute or hour data by range: raw up to
   24 h, minute up to 7 days, hour up to 30 days. A response holds at most
   20,000 points.

## Storage

One SQLite file in `DATA_DIR`:

- `pulse.db` for real data;
- `pulse-demo.db` for the synthetic demo, rebuilt at every demo start.

| Table | Contents | Retention (default) |
| --- | --- | --- |
| `metric_sample` | Raw samples | 24 h (`RETENTION_RAW_HOURS`) |
| `metric_rollup` | Minute and hour buckets: avg, min, max, count | minute 7 days, hour 30 days |
| `health_check` | Service-check results | as minute buckets |
| `device`, `agent_status` | Registered devices, last agent report | until deleted |
| `alert_rule`, `alert_rule_state`, `alert`, `alert_event` | Rules, evaluator state, alerts and their timelines | resolved alerts as hour buckets |
| `service_target` | Service checks configured per device | until deleted |
| `owner`, `session`, `registration_token` | Owner account, hashed session IDs, hashed tokens | sessions expire |
| `ingest_batch` | Accepted batch IDs, for idempotent retries | as raw samples |
| `audit_event` | Owner actions with correlation IDs | as hour buckets |
| `metric_definition`, `setting` | The metric allowlist; settings changed on the dashboard | — |

When the database reaches `DISK_QUOTA_MB` (1 GiB by default), ingest answers
503 with `Retry-After` and agents keep buffering. Ingest resumes when usage
falls below 95 % of the quota, either because retention purged old data or
because the owner raised the quota.

## Trust boundaries

| Boundary | Threat | Control |
| --- | --- | --- |
| Browser → server | Any website the owner visits can send requests to `127.0.0.1`. | Host allowlist (DNS rebinding); Origin check on mutations; no CORS; `SameSite=Strict` session cookie; CSRF token; JSON-only bodies; per-address rate limits. First-run setup needs the code from the data directory. |
| Agent → server | A stolen or forged agent token; hostile batches. | Tokens are 256-bit random values; only their hashes are stored and comparisons are constant-time. Each token is scoped to one device. Strict validation, size caps, rate limits, quota. |
| Server → agent | A compromised dashboard steering agents. | Agents accept only a sample period and check targets, probe only URLs on their own allowlist, and reach local addresses only for URLs the allowlist marks `local`. |
| Agent → network | Service checks used for SSRF. | Allowlist, connect-time address checks, no proxy, redirects only to allowlisted URLs, timeout, capped body, no credentials. |
| Server → disk | Unbounded growth. | Retention purge, disk quota gate. |

[security/threat-review.md](security/threat-review.md) goes through the
threat checklist item by item.

## Failure behaviour

| Failure | What happens |
| --- | --- |
| Server down or unreachable | Agents buffer (up to 5,000 samples each) and retry with back-off. On recovery the backlog is delivered oldest first, without duplicates. The dashboard marks data stale. |
| Agent buffer full | The oldest samples are dropped and counted. The device shows as degraded and its report gives the dropped count. |
| Agent clock wrong | Samples more than 2 minutes ahead are refused. The agent compares its clock with the server's and logs which way it is off. |
| Batch refused as invalid | It is dropped (it would never be accepted) and counted, so it cannot block the queue. |
| Live stream interrupted | The dashboard shows "reconnecting", then "stale" after 15 s. It retries with back-off and resumes from its cursor or resyncs. |
| Quota reached | 503 with `Retry-After`; agents buffer; `/health/ready` and the dashboard show it. |
| Rollup worker failing or stalled | `/health/ready` turns 503 and names the check. |

## Decisions

Design decisions and deviations from the specification are recorded in
[adr/](adr/README.md).
