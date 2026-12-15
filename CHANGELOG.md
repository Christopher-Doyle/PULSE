# Changelog

All notable changes to PULSE are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and PULSE uses
[semantic versioning](https://semver.org/).

## [Unreleased]

## [1.0.0] - 2026-12-15

First release.

### Added

- `pulse-agent`: samples CPU, memory and one disk volume every 5 s without
  administrator rights; buffers up to 5,000 samples in memory through a
  server outage and delivers them in batches without duplicates; backs off
  with jitter; warns once when its clock disagrees with the server's.
  Commands `register`, `run`, `status` and `version`.
- `pulse-server serve`: SQLite storage with migrations (backed up before
  migrating), idempotent batch ingest with timestamp and sequence checks,
  minute and hour rollups, tiered retention, a storage quota that pauses
  ingest, and readiness reporting. `migrate`, `reset-owner` and `version`
  commands.
- Dashboard: fleet overview with live gauges and sparklines, device detail
  with history charts that show gaps and agent warm-up, a metric explorer,
  CSV export, settings with a disk-use projection, a command palette and
  keyboard shortcuts, dark and light themes, and an explicit stale state when
  the live stream is lost.
- Alerts: threshold rules with duration, hysteresis and cooldown, evaluated
  on ingest and persisted across restarts; an alert centre with rule
  sentences, state timelines and acknowledgement.
- Service checks: HTTP endpoints configured on the dashboard and probed by
  the device's agent every 30 s, subject to the agent's local allowlist.
- Live updates over server-sent events with replay and resync.
- `pulse-server demo`: a deterministic synthetic fleet in its own database,
  driven through the real ingest path, read-only and labelled synthetic.
- Release archives for Windows x64, Linux x64 and arm64, and macOS on Apple
  silicon, with SHA-256 checksums and CycloneDX SBOMs.
- Documentation: architecture, API (OpenAPI), data collection, operations,
  ADRs, requirements traceability, threat review, benchmark and a five-minute
  demo script.

### Security

- Loopback binding by default; other addresses need TLS. Host header
  allowlist, Origin checks, CSRF tokens, `SameSite=Strict` cookies, JSON-only
  request bodies and a strict Content-Security-Policy.
- One owner account (Argon2id), claimed with a one-time setup code from the
  data directory; sessions capped at seven days; sign-in, setup, agent
  registration and demo sessions rate limited per client address.
- Agent, registration and session tokens are random 256-bit values stored
  only as hashes. Registration tokens are single-use, expire after 15
  minutes, and only a token bound to a device can re-register it.
- Service-check probes refuse link-local, metadata, reserved and
  documentation addresses at connect time (including their IPv6 spellings),
  reach local addresses only when both the owner and the agent's allowlist
  allow it, and follow redirects only to allowlisted URLs.
- Live streams end when their session ends and are capped per client
  address.

[Unreleased]: https://github.com/Christopher-Doyle/PULSE/compare/v1.0.0...HEAD
[1.0.0]: https://github.com/Christopher-Doyle/PULSE/releases/tag/v1.0.0
