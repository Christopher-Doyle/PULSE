# Development status

Status vocabulary: **implemented** (code exists), **tested** (automated tests
cover it), **verified** (exercised end to end against a running build).

## Current milestone

M0 — repository foundation.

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

- Repository hygiene, licence, Go module, web scaffold, build scripts, CI.

## What remains

See [requirements-traceability.md](requirements-traceability.md).
