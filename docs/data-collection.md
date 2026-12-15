# What PULSE collects

PULSE is built so that its agent can run on a personal computer without being
trusted with anything personal. This page lists everything the agent reads and
sends, and what it never touches. It describes the code in `internal/collector`
and `internal/agent`; if the two ever disagree, the code is wrong.

## What the agent reads

Every reading comes from an aggregate operating-system counter available to an
ordinary user account. The agent never asks for administrator or root rights.

| Metric | Unit | Source |
| --- | --- | --- |
| `cpu.utilisation` | percent | Change in the system-wide CPU time counters between two readings (busy time / elapsed time). The first reading after start only sets the baseline and is not sent. |
| `memory.utilisation` | percent | Used physical memory / total physical memory. |
| `memory.used`, `memory.total` | bytes | The same two figures. |
| `disk.utilisation` | percent | Used space / total size of one volume. |
| `disk.used`, `disk.total` | bytes | The same two figures. |

The disk metrics cover exactly one volume, chosen explicitly: the system drive
(`C:\`) on Windows and `/` elsewhere, or the path given with
`pulse-agent run --volume`. Its path is sent as the `volume` label. Nothing
inside the volume is read; only its total and used size.

If a counter cannot be read, or reports a total of zero, no sample is sent for
it. The agent never fills in a value it did not measure.

## Service checks

If service checks are configured for a device, its agent also sends an HTTP
GET to each of them every 30 seconds and reports whether it succeeded, the
status code, the time taken and, on failure, a short category such as
`timeout` or `refused`. The response body is read only to finish the request
(at most 64 KiB) and is neither kept nor sent.

A check is probed only if **both** are true:

1. it is configured on the dashboard for this device, and
2. its URL is listed in `allowlist.txt` next to the agent's credentials (one
   URL per line, `#` for comments; `pulse-agent run --allowlist <file>` or
   `PULSE_AGENT_ALLOWLIST` choose another file). The file is re-read when it
   changes.

```text
# allowlist.txt
https://status.example.com/health
local http://127.0.0.1:8080/ready
```

So a misconfigured or compromised server cannot point the agent at arbitrary
addresses. In addition, the agent checks the address it actually connects to,
after DNS resolution. A loopback or private address (127.0.0.0/8, ::1, RFC 1918,
100.64.0.0/10, fc00::/7, fec0::/10) is probed only when the check is marked
"Local network" on the dashboard **and** its allowlist line starts with `local`,
so neither the server nor the agent's file alone opens the local network.
Link-local addresses (including the 169.254.169.254 cloud metadata service),
other known metadata addresses, multicast, unspecified, reserved, documentation
and benchmarking ranges are never probed. IPv6 forms that carry an IPv4
address are judged by that address (NAT64 64:ff9b::/96, 6to4 2002::/16), and
Teredo, IPv4-compatible and local-use NAT64 addresses are refused. No proxy is used,
redirects are followed only to other allowlisted URLs, and no cookies,
credentials or custom headers are sent.

## What else is sent

- **At registration:** a device label (the computer's host name unless
  `--label` is given), the platform (for example `windows/amd64`) and the agent
  version.
- **With every batch:** the agent's own state (starting, healthy or degraded),
  how many samples are still queued, how many it has discarded, how many
  deliveries failed, its version and when it started.

## What the agent never does

- It does not list processes, read command lines, window titles, file names or
  file contents, browsing history, clipboard, keystrokes or network traffic.
- It does not run commands or scripts, and the server has no way to ask it to.
- It opens no listening port and accepts no remote control of any kind. It
  only makes outbound requests to the one server it registered with.

## Where the data goes

- Only to the server origin given at registration. Plain `http` is accepted
  only to a loopback address (`127.0.0.1`, `::1`, `localhost`); any other
  server must use `https`. Redirects are never followed, so the agent token
  cannot be passed to another host.
- Neither the agent nor the server sends anything to third parties: no
  telemetry, analytics or update checks.

## What is kept on the computer running the agent

- **Credentials:** `agent.json` in the user's configuration folder
  (`%AppData%\pulse\agent.json` on Windows, `~/.config/pulse/agent.json` on
  Linux, `~/Library/Application Support/pulse/agent.json` on macOS), holding
  the server address, device ID, label and agent token. On Linux and macOS it
  is created with mode 0600 and the agent refuses to start if others can read
  it. The token is never printed or logged.
- **Allowlist:** `allowlist.txt` beside it, written by you; the agent only
  reads it.
- **Buffer:** while the server is unreachable, samples wait in memory, up to
  5,000, and check results up to 500 (the oldest are discarded first and
  counted). The buffer is not written to disk, so results not yet delivered
  are lost if the agent stops.

## What the server keeps, and for how long

Samples are stored in the server's SQLite database and summarised into
1-minute and 1-hour buckets. Defaults, adjustable in Settings:

| Data | Kept for |
| --- | --- |
| Raw samples | 24 hours |
| 1-minute buckets | 7 days |
| 1-hour buckets | 30 days |

A disk quota stops new samples from being accepted once it is reached; agents
keep buffering until space is freed.

## Deleting data

- **Delete a device** (Device page) removes the device, its samples, buckets,
  alerts, service checks with their results, and agent status, and
  invalidates its token.
- **Delete a check** (Service checks) removes it and all its results.
- **Purge** (Settings) removes every sample, bucket and service-check result.
  Devices, alert rules, alert history, check targets and settings are kept.
- **Unregister an agent** by deleting the device on the dashboard and the
  `agent.json` file on the computer.

The synthetic demo (`pulse-server demo`) writes to its own database file,
`pulse-demo.db`. It never contains real measurements and is rebuilt on every
start.
