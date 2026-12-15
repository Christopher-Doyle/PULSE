# Threat review

Status of PULSE against a fixed list of attack classes, and the findings of
the security review held before v1.0.0, with what was done about each.

Each item is classified as **mitigated**, **partially mitigated**,
**outstanding** or **not applicable** (with the reason). "Mitigated" means a
control exists in the code and a test exercises it; the test is named where
there is one.

## Scope and assets

- **pulse-server**: HTTP API, live event stream, embedded dashboard, SQLite
  database. Binds `127.0.0.1:4320` by default; any other address is refused
  unless TLS is configured (`internal/config`).
- **pulse-agent**: collects numeric CPU, memory and disk metrics, probes
  service URLs that both the owner and the machine's allowlist name, and
  sends batches to the server. It runs as an ordinary user, never as a
  service, and exposes no listening port.
- **Assets**: the owner account, session cookies, agent tokens, registration
  tokens, metric history, and the reachability of the agent's network (the
  probe is the one place the server can make an agent connect somewhere).

Trust boundaries are drawn in [architecture.md](../architecture.md#trust-boundaries).

## Method

A full read of the Go and TypeScript sources by a reviewer who had not
written them, with throwaway tests written against the running code to
confirm each finding. Every finding below was then either fixed (with a
regression test kept in the repository) or recorded here with its reason.
Dependency and code scanning run in CI: `govulncheck`, `npm audit
--audit-level=high`, CodeQL and Dependabot.

## Attack classes

| # | Class | Status | Notes |
| --- | --- | --- | --- |
| 1 | HTTP/2 Rapid Reset | Partially mitigated | HTTP/2 is only offered with TLS (the default is plain HTTP/1.1 on loopback). With TLS, Go's server (1.27.5) bounds concurrently running handlers to the stream limit, which is set to 100, with 64 KiB frames, a 16 KiB header limit, read-header, idle and write timeouts, and HTTP/2 write-byte and ping timeouts. There is no separate per-connection limit on reset frames, so a client can still spend some CPU on resets. |
| 2 | Long usernames and Unicode normalisation | Mitigated | Usernames must match `^[a-z0-9._-]{1,32}$` (ASCII only), so no two spellings normalise to one name. Passwords are 12–128 characters of valid UTF-8, hashed as typed; they are not normalised, so the same password typed in a different Unicode form will not match (a usability limit, not a bypass). |
| 3 | SAML authentication bypass | Not applicable | There is no SAML or other federated sign-in; one local owner account with a password. |
| 4 | Email spoofing | Not applicable | PULSE sends no email and has no email-based sign-in or recovery. Owner recovery is a command run on the server (`reset-owner`). |
| 5 | GraphQL alias and batching abuse | Not applicable | There is no GraphQL endpoint; the API is a fixed set of REST routes with per-route size limits. |
| 6 | 2FA code replay | Not applicable | There is no second factor. Sign-in is rate limited per client address (`TestSignInLimitsArePerClientAddress`). |
| 7 | ReDoS | Mitigated | Go's `regexp` is RE2: matching is linear in the input, with no backtracking. The few patterns used are fixed in code; no user-supplied patterns are compiled. |
| 8 | JWT algorithm confusion | Not applicable | No JWTs. Sessions, agent tokens and registration tokens are random 256-bit values; only their SHA-256 hashes are stored and compared in constant time. |
| 9 | HTTP request smuggling | Not applicable | PULSE ships no proxy and expects none in front of it. Go's HTTP/1.1 parser rejects requests with both `Content-Length` and `Transfer-Encoding` and other ambiguous framing. Anyone who adds a reverse proxy takes on its configuration. |
| 10 | Web cache poisoning | Mitigated | API and health responses are `Cache-Control: no-store`. Static assets have content-hashed names and are immutable. Responses never vary on unkeyed headers: the Host header must be one of the configured names (`TestHostHeaderNotAllowlistedRejected`) and forwarded-host headers are ignored. |
| 11 | Spoofed client-IP headers | Mitigated | `X-Forwarded-For`, `X-Real-IP` and similar headers are never read. Rate limits and logs use the TCP peer address only (`httpx.ClientIP`), so a client cannot dodge a per-address limit or frame another address. |
| 12 | Database / row-level authorisation bypass | Mitigated | One owner sees everything; agents can write only their own device's data (the device is taken from the authenticated token, never from the body). All SQL is parameterised. Re-registering a device needs a token the owner bound to that device (finding L1, `TestReRegistrationNeedsATokenBoundToTheDevice`). |
| 13 | Insecure deserialisation | Mitigated | Only JSON is accepted, decoded strictly into fixed structs: `application/json` required, unknown fields rejected, size capped per route, one object per body (`TestMutationsRequireAJSONContentType`). Nothing is decoded into interfaces that select types. |
| 14 | SSRF (health probes) | Mitigated | Probes run in the agent, not the server. A URL is probed only if the owner configured it and the machine's `allowlist.txt` lists it. Only http and https; no proxy, cookies, credentials or custom headers. The resolved address is checked at dial time, which defeats DNS rebinding; loopback and private addresses need both the owner's "Local network" setting and a `local` allowlist line. Link-local, metadata, reserved, documentation and benchmarking ranges are never dialled, and NAT64 and 6to4 forms are judged by their IPv4 address. Redirects are followed only to other allowlisted URLs. A hard timeout applies and at most 64 KiB of the body is read (findings L2; `TestAddressAllowed`, `TestLocalAddressesNeedBothTheServerAndTheAllowlist`). |
| 15 | Path traversal | Mitigated | Static files are served from an embedded `fs.FS`, which rejects `..` and absolute paths. No file path is ever taken from a request. The data directory and the agent's files come from configuration only. |
| 16 | Open redirects | Mitigated | The server issues no redirects to request-supplied locations. The dashboard navigates only to its own routes. |
| 17 | Prototype pollution | Mitigated | The dashboard never merges untrusted objects into shared objects or prototypes; API data is read as plain JSON into typed state. No `dangerouslySetInnerHTML`. A strict CSP (`script-src 'self'`) limits the effect of any script injection. |
| 18 | Mass assignment | Mitigated | Every write decodes into a request struct holding only the editable fields, with unknown fields rejected. Server-owned fields (IDs, timestamps, owner) cannot be set (`TestSetupValidatesCredentials` covers extra fields on setup). |
| 19 | CSRF | Mitigated | Session cookie is `HttpOnly; SameSite=Strict`. Every state-changing request needs an `Origin` that matches the server and, once signed in, a per-session CSRF token. JSON bodies must declare `application/json`, which forces a CORS preflight that is never granted. Before sign-in, first-run setup additionally needs the setup code from the data directory (finding M1). |
| 20 | XXE | Not applicable | No XML is parsed anywhere. |

## Review findings

Severity: **M** medium, **L** low. All were found in the pre-release review.

| ID | Finding | Status | What was done |
| --- | --- | --- | --- |
| M1 | Whoever first reached a server without an owner, or one just reset with `reset-owner`, could create the owner account. | Mitigated | Setup needs a one-time code written to `setup-code.txt` in the data directory (mode 0600); only the file's path is logged. `reset-owner` writes a new one. (`TestSetupNeedsTheCodeFromTheDataDirectory`, `TestSetupNeedsTheSetupCode`) |
| M2 | Sign-in and agent registration were each limited by one global bucket, so failed attempts from anywhere locked the owner out or blocked enrolment. | Mitigated | Limits are per client address, with a looser global backstop that bounds password hashing. (`TestSignInLimitsArePerClientAddress`, `TestRegistrationLimitIsPerClientAddress`) |
| L1 | Any registration token could rotate any device's agent token through `replace_device_id`. | Mitigated | Tokens can be bound to one device (migration 0004). Only a bound token re-registers that device, an unbound one only enrols a new device, and a refused attempt leaves the token unused. The device page issues bound tokens. |
| L2 | Address classifier gaps: NAT64, 6to4, Teredo and IPv4-compatible forms of blocked addresses; reserved, benchmarking and documentation ranges; Alibaba Cloud metadata; local access decided by the server alone. | Mitigated | As in class 14 above. |
| L3 | Demo mode created a database session for every cookieless request; the stream limit was global only. | Mitigated | New demo sessions are limited per address; each address may hold at most eight streams. (`TestDemoSessionsAreLimitedPerAddress`, `TestStreamsAreCappedPerAddress`) |
| L4 | `APP_ENV` defaulted to `development`, which trusts the Vite dev server's origin; a missing `Content-Type` was accepted. | Mitigated | Default is `production`; JSON bodies must say so. |
| L5 | No server write timeout. | Mitigated | 60 s write timeout (the event stream moves its own deadline on each write) and HTTP/2 write-byte and ping timeouts. |
| L6 | Sessions slid forever while used; an open event stream survived sign-out. | Mitigated | Sessions end seven days after sign-in regardless of use (`TestSessionHasAnAbsoluteLifetime`). Streams re-check the session at each 15 s heartbeat and close once it is gone (`TestSigningOutEndsTheEventStream`). |
| L7 | Service-check and alert-rule names could contain control and bidirectional-override characters. | Mitigated | All user-visible names now share one printable-text rule (`TestPrintable`). |
| L8 | `/health` and `/health/ready` are public and report the version and commit. | Outstanding (accepted) | They are meant for local supervisors and bind to loopback by default. A version string helps an attacker who can already reach the port only marginally; hiding it would make support harder. Put the server behind TLS and an allowlisted host if it must be reachable from elsewhere. |
| L9 | The registration token can be given as a command-line argument, visible to other local users in the process list. On Windows the agent's credentials rely on the user-profile directory's default permissions. An unused registration token cannot be revoked. | Partially mitigated | The command the dashboard shows uses `--token`, so the token is visible in the process list while `register` runs (about a second); setting `PULSE_REGISTRATION_TOKEN` instead avoids that. Registration tokens are single-use, expire after 15 minutes, and are worthless once used. On Unix the credentials file is created 0600 and the agent refuses a readable one; on Windows it lives under the user's own `%APPDATA%`, which other standard users cannot read by default. |
| L10 | gopsutil shells out to system commands on Solaris and AIX. | Not applicable | Release builds are for Windows, Linux and macOS only, where the agent's metric calls read system APIs and `/proc` directly and start no processes. |
| L11 | All agents share one storage quota, so one misbehaving or compromised agent can fill it and pause ingest for everyone. | Outstanding (accepted) | Ingest is rate limited per agent and batches are size-capped, which slows this down; the dashboard shows quota use and the owner can delete a device and its data. Per-device quotas are not implemented. |

## Checked and found sound

Route authorisation (every `/api/v1` route except sign-in, setup, session
state and agent endpoints requires a session; agent endpoints require an
agent token); SQL parameterisation; session fixation (a new session ID at
every sign-in); timing (constant-time comparison of every secret, a dummy
password hash for unknown usernames); Argon2id parameters (19 MiB, 2 passes,
1 lane); token handling and log redaction; CSP and security headers; CSV
export neutralises cells starting with `=`, `+`, `-`, `@`, tab or newline;
ingest limits (batch size, sample count, clock skew, per-agent rate); bind
rules; DNS rebinding (Host allowlist); no telemetry or third-party requests;
the agent's boundaries (no command execution, no process lists, no file
contents); data directory created 0700 on Unix.
