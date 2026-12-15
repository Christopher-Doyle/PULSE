# Development status

Status vocabulary: **implemented** (code exists), **tested** (automated tests
cover it), **verified** (exercised end to end against a running build).

## Current milestone

M11 — release 1.0.0. M0–M10 (foundation, storage, ingest, HTTP API, live
stream, synthetic demo, dashboard, alerts, the agent, service checks and
hardening) are complete, the acceptance checklist in
[requirements-traceability.md](requirements-traceability.md) passes, CI is
green and a clean-clone test passed on Windows.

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
- `pulse-server serve`: owner setup (with a one-time setup code from the
  data directory) and login (Argon2id, CSRF, limited per client address,
  sessions capped at seven days), agent registration, re-registration with a
  token bound to the device, device, metrics, CSV export and settings APIs;
  Host allowlist, Origin checks, JSON-only bodies and strict security
  headers. `reset-owner` for a lost password.
- Live event stream (SSE) with replay and resync; streams close when their
  session ends and are capped per client address.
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
  request-forgery protections checked at dial time; local addresses need
  both the owner's setting and a `local` allowlist line. The Service checks screen
  shows recent results, the last hour's success rate and why a check fails.

- Tests beyond unit level: the agent against a real server through an
  outage, clock skew, failing and refused probes, readiness failures, quota
  and rate limits; Playwright tests of the demo with axe in both themes; a
  30-minute load benchmark ([benchmark.md](benchmark.md)).
- Security review with every finding fixed or recorded
  ([security/threat-review.md](security/threat-review.md)).
- Visual QA of every screen at 1920, 1366 and 390 px in both themes, with
  zero serious or critical axe findings.
- Release packaging: archives for four platforms with SHA-256 checksums,
  CycloneDX SBOMs ([sbom/](sbom/README.md)), a tag-driven release workflow,
  README, demo script, changelog, contributing guide and security policy.

## Not yet built

- PU-F09 (P1): app-specific counters.
- The roadmap items in the README.

## Known issues

- One run of the device page's axe test failed during development without
  leaving its report; it did not recur in 100 further runs spanning the demo's
  alert, offline and recovery states, and CI has passed since.

## What remains

See [requirements-traceability.md](requirements-traceability.md).
