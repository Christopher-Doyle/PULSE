# Development status

Status vocabulary: **implemented** (code exists), **tested** (automated tests
cover it), **verified** (exercised end to end against a running build).

## Current milestone

M5 — web design system. M0–M4 (foundation, storage, ingest, HTTP API,
live stream and synthetic demo) are complete on the server side.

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

## Not yet built

- Dashboard UI (M5–M6), alert evaluation (M7), the agent (M8), service-check
  probing and its API (M9).

## What remains

See [requirements-traceability.md](requirements-traceability.md).
