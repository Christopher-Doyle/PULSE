<div align="center">

# PULSE

### Understand your systems in real time, from one lightweight dashboard.

**Systems engineering · Go · WebSockets · React · Time series**

![Status](https://img.shields.io/badge/status-planned%20%7C%20Dec%202026-64748b?style=flat-square) ![Focus](https://img.shields.io/badge/focus-pulse-f59e0b?style=flat-square) ![Budget](https://img.shields.io/badge/software%20budget-R0-16a34a?style=flat-square)

[Overview](#overview) · [Features](#planned-capabilities) · [Architecture](#architecture) · [Data & APIs](#data-model-and-api-contract) · [Roadmap](#roadmap)

</div>

---

## Overview

PULSE is a lightweight system observability platform. An agent collects selected host metrics, a backend validates and stores them, and a real-time dashboard helps a developer understand health, capacity and trends. The focus is on **resource-efficient collection**, correct time-series handling and an intuitive monitoring experience.


---

## Project status

> **Planned · December 2026** — This repository currently contains the product blueprint and planned implementation. Features, security controls, APIs, tests, and performance targets described below are **design goals, not claims of implemented functionality**. Demo links, screenshots and benchmarks will be added only after verification.

## Design principles

- **Local-first and cost-aware:** development should be possible with free/open-source tooling and without paid API subscriptions.
- **Secure by default:** least privilege, explicit trust boundaries, secret redaction, and safe defaults.
- **Reliable by design:** predictable state transitions, useful error messages, idempotent operations where applicable, and observable failures.
- **Honest engineering:** reproducible demos and tests; no fabricated measurements or feature-complete badges.
- **Accessible interfaces:** responsive layouts, keyboard navigation, legible contrast and helpful empty states.


## Planned capabilities

| Capability | Intended behaviour |
| --- | --- |
| Lightweight agent | Sample CPU, memory, disk and selected host health metrics |
| Ingestion | Authenticate agents, validate envelopes and handle duplicates |
| Live dashboard | Stream recent metrics with reconnect and stale-data states |
| History | Query bounded time ranges with downsampling |
| Alert rules | Raise alerts for thresholds sustained over a configurable duration |
| Host overview | Compare one or more explicitly enrolled machines |
| Export | Download a limited selected metric series |
| Resilience | Bound buffers, support graceful shutdown and limit data retention |

## Architecture

The diagram below is a **target architecture** and may evolve through documented architecture decision records (ADRs).

```mermaid
flowchart LR
    H[Enrolled host] --> AG[Go collector agent]
    AG -->|Authenticated HTTPS| IN[Ingestion service]
    IN --> TS[(Time-series store)]
    TS --> Q[Query and aggregation API]
    Q --> WS[WebSocket updates]
    Q --> UI[React dashboard]
    WS --> UI
    IN --> AL[Alert evaluator]
    AL --> TS
```

### Core workflow

1. An operator explicitly registers a machine and provisions a scoped ingestion token.
2. The agent samples selected OS metrics at a bounded interval and attaches a host ID and timestamp.
3. The ingestion service checks token scope, payload size, timestamp drift and duplicates.
4. Valid samples enter a time-series store with a retention policy.
5. Query endpoints return windowed aggregates; the live channel pushes recent updates.
6. Alert rules check sustained breaches with hysteresis and cooldown periods.
7. The UI indicates live, delayed, disconnected and stale states without pretending stale values are current.

### Proposed technology stack

| Layer | Proposed choice | Rationale |
| --- | --- | --- |
| Agent | Go | Small binaries, concurrency and cross-platform reach |
| API | Go HTTP service | Efficient metric ingestion and query handling |
| Streaming | WebSockets | Live dashboard updates |
| Data | SQLite for single-host MVP; PostgreSQL optional | Cost-free baseline with expansion path |
| UI | React + TypeScript | Interactive metrics views |
| Tests | Go tests, Vitest and browser E2E tests | Sampling, ingest and streaming correctness |

## Data model and API contract

The following are **draft entities and endpoint shapes** to guide implementation. They are not deployed APIs.

### Primary data entities

- `hosts`: `id`, `display_name`, `registered_at`, `last_seen_at`
- `agent_tokens`: `id`, `host_id`, `token_hash`, `created_at`, `revoked_at`
- `metric_samples`: `host_id`, `metric_name`, `sampled_at`, `value`, `unit`, `sequence`
- `alert_rules`: `id`, `host_id`, `metric`, `operator`, `threshold`, `duration_seconds`
- `alert_instances`: `id`, `rule_id`, `state`, `opened_at`, `resolved_at`
- `system_events`: ingest failures, disconnects and configuration changes

Use uniqueness on `(host_id, metric_name, sampled_at, sequence)` and reject unknown metric names or inconsistent units.

### Planned HTTP interface

```http
POST /api/v1/ingest
GET  /api/v1/hosts
GET  /api/v1/hosts/{id}/metrics?from=...&to=...&step=...
GET  /api/v1/alerts
POST /api/v1/alert-rules
GET  /api/v1/live                # WebSocket upgrade
```

Live clients authenticate separately from agent ingestion and must only receive authorised host data.

## Security and privacy

Agents run with minimum operating-system privileges; no shell or remote-control capability is part of the MVP. Bind services to localhost by default, hash agent tokens at rest and require TLS for traffic beyond loopback. Apply input cardinality caps, bounded retention, query time limits and protections against malformed or high-volume metric payloads.

## User journey

**Planned local workflow (after implementation):** run the API and dashboard, register the local machine, start the Go agent with a scoped token, open a localhost dashboard, inspect live CPU and memory graphs, configure a safe threshold alert, and verify that disconnects are visible. Setup and observed performance figures will be added only when tested.

## Expected repository structure

```text
pulse/
├── cmd/agent/                # Host collector executable
├── cmd/server/               # Ingestion and query server
├── internal/collector/        # OS-specific sampling
├── internal/ingest/           # Validation and persistence
├── internal/alerts/           # Rule evaluation
├── apps/web/                 # React monitoring dashboard
├── tests/                    # Unit, integration and load tests
├── docs/                     # Protocol, deployment and benchmarks
├── .github/workflows/
└── README.md
```

## Definition of done — first working release

- A local agent collects CPU and memory metrics using bounded sampling overhead.
- Duplicate or unauthorised metric batches are rejected or safely deduplicated.
- The dashboard shows live values, history and explicit disconnected/stale status.
- A sustained rule breach opens an alert; hysteresis prevents rapid flapping.
- A restart does not corrupt stored history or silently lose configuration.
- Benchmark results include test hardware, workload and methodology.


## Engineering standards

| Area | Standard |
| --- | --- |
| Version control | Small, descriptive commits to `main` during solo development |
| Quality | Linting, formatting, type checks, unit tests and integration tests |
| Documentation | Architecture decisions, API examples, threat model and setup instructions |
| Security | No credentials in Git; dependency review; input validation; least-privilege defaults |
| Demos | Clearly labelled synthetic/fixture data where used; no misleading production claims |
| Budget | R0 target for tools and service subscriptions; cloud deployment is optional |

## Roadmap

- [ ] **Foundation:** repository structure, developer setup, linting and CI
- [ ] **Core:** implement the primary workflow end-to-end with deterministic fixtures
- [ ] **Reliability:** input validation, state/error handling, security controls and automated tests
- [ ] **Experience:** responsive dashboard, accessibility and understandable feedback
- [ ] **Release:** documented local demo, screenshots, reproducible test results and v0.1.0 tag

## Contributing

This is initially a solo portfolio project. Suggestions and thoughtful issues are welcome once development begins. Before opening a pull request, explain the problem, proposed change, tests and any security impact.

## Maintainer

Built by **[Christopher Doyle](https://github.com/Christopher-Doyle)** as part of a four-project December 2026 engineering portfolio series.

## Licence

A licence has **not yet been selected**. Until a licence file is added, please do not assume permission to reuse or redistribute the code. The README and project plan are provided for viewing.
