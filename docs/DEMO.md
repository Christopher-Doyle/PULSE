# Five-minute demonstration

A script for showing PULSE to someone in five minutes, using the built-in
synthetic demo. Everything on screen is synthetic and labelled so.

## Before you start

```powershell
.\scripts\demo.ps1          # Linux or macOS: make demo
```

Open <http://127.0.0.1:4320> and leave it on the fleet page. The demo follows
the clock, so pick your moment:

| When (minutes past the hour, in any whole-hour time zone) | What happens |
| --- | --- |
| :00, :20, :40 | `demo-build-runner` CPU spikes above 90 %. Its alert is pending at once, **fires** 2 minutes in, stays firing through a 2-minute plateau at 84 % (minutes 4–6) (between the fire and clear levels), and **resolves** about 6½ minutes in. |
| :00–:06, :30–:36 | `demo-laptop` stops reporting (lid closed) and shows **offline** after 30 s, then returns with a CPU warm-up. |
| Every 45 minutes, counted from midnight UTC (00:00, 00:45, 01:30, …) | `demo-media-pi` reports a delivery backlog and shows **degraded** for 3 minutes. |

Starting about 2 minutes after :00, :20 or :40 puts a firing alert on screen
for the middle of the demo.

## 00:00–00:30 — What it is

- The [README](../README.md): the screenshots and the architecture diagram.
  An agent on each machine sends numbers to one server, which stores them,
  evaluates alerts and streams them to the dashboard.
- Switch to the running demo: six devices, each with live gauges and a
  heartbeat age.

## 00:30–01:15 — The problem and the trust boundary

- The problem: knowing what your own few machines are doing, now and over
  the past week, without a hosted service or a heavyweight stack.
- The trust boundary: the agent sends numbers only. No processes, no file
  contents, no commands from the server, no admin rights
  ([data-collection.md](data-collection.md)). The server binds to localhost
  and refuses anything else without TLS.
- Technology: Go agent and server, SQLite, server-sent events, React. One
  binary each, no external services ([ADRs](adr)).

## 01:15–03:00 — From live data to an alert

1. On the fleet page, point at `demo-build-runner`: CPU pinned above 90 %.
2. Open it. The gauges, then the history charts: raw samples, with the
   alert's fire and clear thresholds drawn on the CPU chart. Change the range
   to 24 hours to show minute buckets and the earlier spikes.
3. Open **Alerts**. "Build runner saturated" is firing. Open it: the rule in
   one sentence (above 90 % for 2 minutes, clears below 75 % for 30 s, 5-minute
   cooldown) and the state timeline (pending, firing).
4. Back on the device page, export the CPU history to CSV and open it: one
   row per sample, with a `synthetic` column.

## 03:00–04:00 — Failure and recovery

Pick one:

- **The server goes away.** Stop the demo with Ctrl+C. Within 15 s the
  dashboard says the stream is stale and hatches every tile: old values are
  never shown as current. Start the demo again; the dashboard reconnects and
  resyncs by itself.
- **A device goes away.** During :00–:06 or :30–:36, `demo-laptop` is offline
  on the fleet page and on its own page, with how long since it was last
  seen. When it returns, its CPU chart shows the agent's warm-up rather than
  a made-up value.
- **The alert clears properly.** If the spike is in its plateau, the CPU is
  at 84 %: below the fire level but above the clear level, so the alert stays
  firing instead of flapping. It resolves only after 30 s below 75 %.

## 04:00–05:00 — How it is built and tested

- `.\scripts\test.ps1` runs the Go and dashboard tests; the end-to-end tests
  drive this same demo in a browser with accessibility checks
  (`cd web; npm run e2e`).
- The source tree: `cmd/` (the two programs), `internal/` (ingest, store,
  alerts, stream, agent), `web/` (dashboard).
- Decisions: [docs/adr](adr). Security: [threat review](security/threat-review.md).
  Cost: [benchmark](benchmark.md).
- What is next: the roadmap at the end of the README (Prometheus adapter,
  remote enrolment over TLS, trace and log correlation).
