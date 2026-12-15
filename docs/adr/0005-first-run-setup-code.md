# 0005 — One-time setup code for the first owner

Supersedes the first-run part of [0002](0002-api-gaps-auth-targets-health.md).

## Context

ADR 0002 let whoever first opened the dashboard create the owner account.
The server binds to loopback by default, but any local user, or any process
that can reach the port, could win that race, and the same window reopened
after `pulse-server reset-owner`. The pre-release security review rated this
the most serious finding.

## Decision

While no owner exists, the server writes a one-time setup code to
`setup-code.txt` in its data directory, readable only by the account that
runs the server (mode 0600 on Unix). It logs the file's path, never the code.
`POST /api/v1/auth/setup` requires the code (`setup_code`); a wrong or
missing code is refused and audited, and attempts are rate limited per
client address. The file is deleted once the owner exists.
`reset-owner` writes a new code and prints the path.

The code is 20 characters from a 32-symbol alphabet without look-alike
characters (100 bits), shown in groups of four; case, spaces and dashes are
ignored when it is entered, and it is compared in constant time.

## Consequences

- Claiming a server now needs read access to its data directory, which is
  the same trust needed to read its database.
- One extra step on first run: the dashboard asks for the code and says
  where to find it.
- Tools that automate setup (the load benchmark) read the code from the
  data directory they started the server with.
