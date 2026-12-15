# 0003 — Live updates over server-sent events

## Context

The dashboard must show new samples, device status changes and alert
transitions within seconds, and must say plainly when its data has gone
stale. Updates flow one way, from server to browser. The options were
polling, WebSockets and server-sent events (SSE).

Polling every few seconds multiplies requests by the number of open tabs
and still leaves the client guessing what changed. WebSockets are
bidirectional, which PULSE does not need, and bypass the browser's ordinary
HTTP handling (cookies with `SameSite`, CSP `connect-src`, Origin checks)
in ways that would need their own care.

## Decision

`GET /api/v1/live` is an SSE stream behind the same session and Host and
Origin checks as every other API route.

- Each event has an ID `<epoch>-<sequence>`. The server keeps the last 2,048
  events in memory, so a client that reconnects with `Last-Event-ID` gets
  exactly what it missed.
- If the cursor is unknown, too old, or the client fell behind (its 256-event
  buffer filled), the server sends a `resync` event and the client refetches
  the snapshot from `GET /api/v1/overview`, whose `stream_cursor` lets it
  resume without a gap.
- A comment line every 15 s keeps proxies and the browser from timing the
  connection out; the dashboard marks data stale after 15 s without an event
  or heartbeat. At each heartbeat the server also re-checks the session, so a
  stream ends when its session does.
- Streams are capped at 32 in total and 8 per client address.

## Consequences

- One long-lived HTTP response per tab, served by the standard library with
  no extra dependency; the browser's `EventSource` reconnects by itself.
- The event history is in memory: after a server restart every client
  resyncs from the snapshot. That is cheap at PULSE's scale.
- Events are hints to update local state, not the source of truth; the
  snapshot endpoints remain authoritative, which keeps the client logic for
  gaps simple.
