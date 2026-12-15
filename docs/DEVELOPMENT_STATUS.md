# Development status

Status vocabulary: **implemented** (code exists), **tested** (automated tests
cover it), **verified** (exercised end to end against a running build).

## Current milestone

M10 — hardening. M0–M9 (foundation, storage, ingest, HTTP API, live
stream, synthetic demo, dashboard, alerts, the agent and service checks) are
complete.

## Environment

Recorded on 2026-12-15 on the development machine.

| Item | Value |
| --- | --- |
| OS | Windows 11 Home 10.0.26300 |
| CPU / RAM | Intel Core i5-1335U (10 cores, 12 threads) / 7.6 GB |
| Go | go1.27.5 windows/amd64 (installed from go.dev as a user-level archive) |
| Node / npm | v24.18.0 / 11.16.0 |
| Git | 2.56.1.windows.2 |
| GitHub CLI | not installed; CI status is read from the public GitHub API |
| gcc | not available, so `go test -race` runs in CI on Linux only |

## What works

- Repository hygiene, licence, Go module, web scaffold, build scripts, CI
  (Go on Ubuntu and Windows, race detector on Linux, govulncheck, web lint,
  typecheck, tests and `npm audit`; CodeQL).
- SQLite storage with migrations (backup before migrating), idempotent batch
  ingest, minute/hour rollups, tiered retention and a storage quota gate.
- `pulse-server serve`: owner setup and login (Argon2id, CSRF, rate-limited),
  agent registration and token rotation, device, metrics, CSV export and
  settings APIs; Host allowlist, Origin checks and strict security headers.
- Live event stream (SSE) with replay and resync.
- `pulse-server demo`: a deterministic SYNTHETIC fleet with seeded history
  and live traffic through the real ingest path. Seeding takes about 6 s on
  the machine above (`go test -bench SeedDefault ./internal/demo`).
- Dashboard: fleet tiles with sparklines, device detail (gauges, history
  charts with gaps and warm-up marked, CSV export, rename and delete),
  explorer, settings (registration tokens, retention with a disk projection,
  purge), command palette and keyboard shortcuts.
- Alerts: rules with duration, hysteresis and cooldown evaluated on ingest;
  state persisted so a pending breach survives a restart; alert centre with
  rule sentences, state timelines and acknowledgement; thresholds drawn on
  gauges and charts. The demo replays its rules over the seeded history.
- `pulse-agent register | run | status`: samples CPU, memory and one volume
  without elevated rights, buffers up to 5,000 samples in memory through an
  outage and delivers them in batches of up to 100 every 10 s. Credentials
  are kept in the user's config directory, readable by that account only.
- Service checks: targets configured on the dashboard are probed by the
  device's agent every 30 s, only if also listed in its local allowlist, with
  request-forgery protections checked at dial time. The Service checks screen
  shows recent results, the last hour's success rate and why a check fails.

## Not yet built

- Load, fault and end-to-end browser tests, the benchmark and the security
  review (M10); release packaging and the remaining documentation (M11).
- The disk projection's per-sample constants are initial estimates until the
  M10 benchmark calibrates them.

## What remains

See [requirements-traceability.md](requirements-traceability.md).
