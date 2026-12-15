# PULSE

[![CI](https://github.com/Christopher-Doyle/PULSE/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/Christopher-Doyle/PULSE/actions/workflows/ci.yml)
[![Licence: MIT](https://img.shields.io/github/license/Christopher-Doyle/PULSE)](LICENSE)

PULSE is a small, local observability stack for the machines you look after
yourself. A lightweight agent reports CPU, memory and disk use every five
seconds; a single server stores it, evaluates alert rules and streams it to a
live dashboard. Everything runs on your own hardware, binds to localhost by
default and makes no outside network calls.

![Fleet overview with six synthetic demo devices](docs/screenshots/fleet.png)

| Device detail | Alert centre |
| --- | --- |
| ![Device detail: gauges and history charts](docs/screenshots/device.png) | ![Alert centre: active and recent alerts with their timelines](docs/screenshots/alerts.png) |

The screenshots show the built-in demo: every device and value in them is
synthetic.

## What it does

- **Live fleet view.** Each device's CPU, memory and disk, with a heartbeat
  age, sparklines and status: starting, healthy, degraded or offline, and
  stale when the dashboard itself has lost the live stream.
- **History.** Raw 5-second samples for a day, minute buckets for a week,
  hour buckets for a month (all configurable), drawn with gaps and agent
  warm-up marked rather than smoothed over. CSV export for any range.
- **Alerts.** Threshold rules with a duration, a separate clear threshold
  (hysteresis) and a cooldown, so a spike gives one alert that clears once,
  not a flood.
- **Service checks.** The agent can probe HTTP endpoints you configure, with
  strict limits on what it will connect to.
- **Survives outages.** The agent keeps sampling while the server is down and
  delivers what it buffered, without duplicates, when it comes back.

## How it fits together

```mermaid
flowchart LR
    subgraph host["Each monitored machine"]
        C[Collector<br/>CPU, memory, disk] --> B[(In-memory buffer<br/>5,000 samples)]
        P[Service-check prober] --> B
        B -- "HTTPS or loopback,<br/>batches every 10 s" --> I
    end
    subgraph server["pulse-server"]
        I[Ingest<br/>validation, idempotency] --> S[(SQLite<br/>raw, minute, hour)]
        I --> A[Alert evaluator]
        A --> S
        I --> E[Event hub]
        A --> E
        E -- "server-sent events" --> D
        S -- "snapshot and history" --> D
    end
    D[Dashboard<br/>in the browser]
```

More detail: [docs/architecture.md](docs/architecture.md), the HTTP API in
[docs/api/openapi.yaml](docs/api/openapi.yaml) and the design decisions in
[docs/adr](docs/adr).

## What is collected, and what never is

The agent sends numbers only:

- CPU utilisation (from counter deltas), memory used, total and utilisation,
  and disk used, total and utilisation for one volume;
- for service checks you configure: success, HTTP status code and latency;
- the device label, platform and agent version, at registration.

It **never** collects process lists or command lines, file contents,
browsing history, keystrokes, screen contents, network traffic or user
names. It runs no shell commands, accepts no instructions from the server
other than its sampling interval and the list of checks, opens no listening
port, and needs no administrator rights. A build test fails if the agent
links process, network or host inspection code.

The full account, including where each file lives:
[docs/data-collection.md](docs/data-collection.md).

## Quick start

You need [Go 1.27](https://go.dev/dl/) and [Node.js 24](https://nodejs.org/)
to build. Nothing needs administrator rights.

### Windows (PowerShell)

The demo, with a synthetic fleet and nothing installed:

```powershell
git clone https://github.com/Christopher-Doyle/PULSE.git
cd PULSE
.\scripts\demo.ps1
```

Then open <http://127.0.0.1:4320>. The demo uses its own database and is
read-only.

Monitoring this computer for real:

```powershell
.\scripts\build.ps1
.\bin\pulse-server.exe serve
```

1. The server logs the path of a one-time setup code (by default
   `%LOCALAPPDATA%\pulse-data\setup-code.txt`). Open
   <http://127.0.0.1:4320>, enter the code and create the owner account.
2. In **Settings → Register a device**, create a registration token and copy
   the command shown. In a second PowerShell window, from the `PULSE` folder:

   ```powershell
   .\bin\pulse-agent.exe register --server http://127.0.0.1:4320 --token <token>
   .\bin\pulse-agent.exe run
   ```

The device appears on the dashboard after its first batch, about ten
seconds later. Stop either program
with Ctrl+C. The agent is never installed as a service; start it however you
prefer to start your own programs.

### Linux and macOS

```sh
git clone https://github.com/Christopher-Doyle/PULSE.git
cd PULSE
make demo                      # synthetic demo on http://127.0.0.1:4320
```

For real data: `make build`, then `./bin/pulse-server serve`, and follow the
same steps with `./bin/pulse-agent`. The setup code is in
`~/.local/share/pulse/setup-code.txt` (or `$XDG_DATA_HOME/pulse`).

Prebuilt archives for Windows (x64), Linux (x64, arm64) and macOS (Apple
silicon) are on the [releases page](https://github.com/Christopher-Doyle/PULSE/releases),
with a `SHA256SUMS` file to check them against.

Configuration, backups, upgrades and troubleshooting:
[docs/operations.md](docs/operations.md). A five-minute guided tour of the
demo: [docs/DEMO.md](docs/DEMO.md).

## Testing

| What | Windows | Linux / macOS |
| --- | --- | --- |
| Go and dashboard unit and integration tests | `.\scripts\test.ps1` | `make test` |
| Linters, vet, staticcheck, govulncheck, type check, formatting | `.\scripts\lint.ps1` | `make lint` |
| End-to-end and accessibility tests (Playwright, axe, demo mode) | `cd web; npm run e2e` | `cd web && npm run e2e` |
| Load benchmark | `.\scripts\benchmark.ps1` | `make benchmark` |

CI runs the Go tests on Ubuntu (with the race detector) and Windows, plus
govulncheck, the dashboard checks, `npm audit`, the end-to-end suite and
CodeQL.

## Security

- Binds `127.0.0.1` by default. Any other address is refused unless TLS is
  configured, and requests must carry an allowed `Host` header, which
  defeats DNS rebinding.
- One owner account (Argon2id), claimed with a setup code from the data
  directory. Sessions are `HttpOnly`, `SameSite=Strict` cookies with a CSRF
  token, Origin checks on every change, and a seven-day maximum age.
  Sign-in, setup and registration are rate limited per client address.
- Agent and registration tokens are random 256-bit values, stored only as
  hashes, never logged, compared in constant time. Registration tokens work
  once and expire after 15 minutes.
- Service checks are probed only if both the owner and the monitored
  machine's own allowlist name the URL; the resolved address is checked when
  connecting, and metadata and link-local addresses are never reached.
- No telemetry, no third-party requests at runtime, fonts and assets served
  from the binary, a strict Content-Security-Policy.

The threat review, including what is not mitigated:
[docs/security/threat-review.md](docs/security/threat-review.md). To report
a vulnerability, see [SECURITY.md](SECURITY.md).

## Performance

On a Windows 11 laptop (Core i5-1335U, 7.6 GiB, heavily loaded at the time),
ten simulated devices at the default settings plus one real agent for 30
minutes cost the server about 1 % of one CPU core on average and 17–44 MiB of
memory, and the agent 0.14 % of a core and under 8 MiB. Every sample was
accepted. Median ingest latency was 7 ms, but the tail was long (p99 4.6 s)
during system-wide stalls on that memory-starved machine. Method, raw
figures and caveats: [docs/benchmark.md](docs/benchmark.md).

## Known limitations

- One owner account; there are no other users or roles.
- The agent reports one disk volume, chosen at start (`--volume`).
- The agent's buffer is in memory: samples not yet delivered are lost if the
  agent itself stops.
- Monitoring other machines needs TLS on the server, configured by hand;
  there is no automated enrolment of remote hosts yet.
- All devices share one storage quota; one misbehaving agent can fill it.
- The benchmark covers one machine over loopback, and its latency tail has
  not been explained beyond the memory pressure described in it.
- Release binaries are not code-signed, so Windows SmartScreen and macOS
  Gatekeeper will warn on first run.
- Application-specific counters (a JSON endpoint for your own metrics) are
  not implemented.

## Roadmap

- A read-only Prometheus adapter, so existing exporters can feed PULSE.
- Enrolment of remote hosts over TLS without manual certificate handling.
- Correlating metrics with traces and logs.
- Application counters through a documented JSON endpoint.

## Contributing and licence

See [CONTRIBUTING.md](CONTRIBUTING.md) and the
[changelog](CHANGELOG.md). PULSE is released under the [MIT licence](LICENSE).
