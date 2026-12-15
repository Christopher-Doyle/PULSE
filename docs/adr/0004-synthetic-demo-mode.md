# 0004 — Synthetic demo mode

## Context

PULSE must be demonstrable from a fresh clone with one command, without
installing an agent, without elevated rights and without touching the
user's real data. Screenshots and end-to-end tests also need repeatable
content.

## Decision

`pulse-server demo` runs the ordinary server with a deterministic synthetic
fleet of six devices.

- It uses its own database, `pulse-demo.db`, next to (never instead of) the
  real `pulse.db`. On every start it replaces the synthetic devices and
  reseeds their history: 30 days of hourly buckets, 48 hours of minute
  buckets, 2 hours of raw samples and a day of service-check results.
- Live samples are then produced every 5 s and sent **through the real
  ingest path**, so rollups, alerts, the event stream and the dashboard
  behave exactly as with real agents.
- The scenario is scheduled on wall-clock time: a laptop that goes offline
  for 6 minutes of every 30, a build runner with recurring CPU spikes that
  fire and clear an alert, a NAS volume filling slowly, and so on.
- The demo database is opened with `synchronous=OFF` (no fsync), which makes
  seeding a month of history take seconds. Losing it in a crash costs nothing,
  since it is reseeded on the next start; real databases use
  `synchronous=NORMAL` with the write-ahead log.
- Every visitor gets a read-only demo session; all mutations return 403.
  Devices, exports and the dashboard are labelled SYNTHETIC.

## Consequences

- The demo exercises the same code as production, so it doubles as an
  end-to-end test fixture and screenshot source.
- The demo cannot be used to try registration, settings or alert-rule
  editing; those need `pulse-server serve`.
- Because the scenario follows the clock, tests that depend on a phase (for
  example the laptop being offline) wait for a known window rather than
  relying on fixed data.
