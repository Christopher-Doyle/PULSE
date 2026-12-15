# 0002 — Closing API gaps: owner auth, agent targets, health-check ingestion

## Context

The specification's route table covers ingest, devices, metrics, alerts,
export and the live stream. It leaves three things open:

1. how the dashboard owner authenticates;
2. how an agent learns which HTTP health endpoints to probe;
3. how health-check results reach the server.

Any web page the owner visits can send requests to `127.0.0.1`, so a
loopback-only bind is not an authentication boundary on its own.

## Decision

**Owner authentication.** A single owner account is created on first run.

- `GET /api/v1/auth/session` reports `setup_required`, `signed_out`, `owner` or
  `demo` and, when signed in, the CSRF token.
- `POST /api/v1/auth/setup` creates the owner once; afterwards it returns 409.
- `POST /api/v1/auth/login` and `POST /api/v1/auth/logout`.
- Passwords are hashed with Argon2id. Sessions are random 256-bit IDs stored
  hashed; the cookie is `HttpOnly`, `SameSite=Strict`, and `Secure` under TLS.
- Every cookie-authenticated mutation needs the `X-CSRF-Token` header, and any
  request with an `Origin` header must come from an allowed origin. A Host
  header allowlist blocks DNS rebinding. Login is rate limited.
- Demo mode (`pulse-server demo`) issues a **read-only demo session**
  automatically; every mutation returns 403 `read_only_demo`.

**Agent targets.** Targets are configured in the dashboard
(`PUT /api/v1/service-targets/{id}`). The agent fetches them from
`GET /api/v1/agent/config` with its bearer token, **and** probes a target only
if its URL also appears in the agent's local allowlist file. A compromised or
misconfigured server therefore cannot point the agent at arbitrary URLs.

**Health-check ingestion.** Results travel in the same ingest batch as
samples (`health_checks` array), so they share authentication, size limits,
timestamp validation and idempotency (`UNIQUE (target_id, observed_at, seq)`).
A result for a target that does not belong to the authenticated device is
rejected.

**Other additions**, kept minimal and owner-only: device rename and delete
(typed confirmation), registration-token creation, alert-rule listing and
deletion, service-target CRUD and check history, settings and data purge
(typed confirmation), metric-definition listing, and `GET /api/v1/overview`
as the canonical snapshot the dashboard reloads after a stream resync.

## Consequences

- The dashboard is protected against cross-site requests and DNS rebinding
  even on loopback, at the cost of a one-time setup step.
- Adding a probe target needs two deliberate actions (dashboard + local
  allowlist), which is intentional defence in depth.
- All additions are documented in `docs/api/openapi.yaml`.
