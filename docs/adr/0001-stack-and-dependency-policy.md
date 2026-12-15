# 0001 — Stack and dependency policy

## Context

PULSE is a single-owner, local-first tool. It must build on Windows without a
C toolchain, run with no paid services, and keep its supply chain small enough
to review by hand.

## Decision

- **Go (standard library first)** for the agent and server. `net/http` routing,
  `log/slog` logging, `embed` for the dashboard bundle.
- Third-party Go modules, each reviewed for licence, maintenance and advisories:
  - `github.com/shirou/gopsutil/v4` (BSD-3-Clause) — cross-platform CPU, memory
    and disk counters without elevated privileges. The agent calls only
    `cpu.Times`, `mem.VirtualMemory` and `disk.Usage`. Its platform modules are
    linked per target: `go-ole` and `wmi` on Windows (packaged with `cpu` though
    the agent does not call WMI), `tklauser/go-sysconf` and `numcpus` on Linux
    and macOS, and `ebitengine/purego` on macOS (system calls without CGO).
    `testify`, `go-cmp` and `yaml` appear in `go.sum` only as gopsutil's test
    dependencies and are not compiled into any binary.
  - `modernc.org/sqlite` (BSD-3-Clause) — pure-Go SQLite, so Windows builds need
    no CGO toolchain. Used in WAL mode.
  - `golang.org/x/crypto` (BSD-3-Clause) — Argon2id for the owner password.
- Static analysis tools (`staticcheck`, `govulncheck`) run at pinned versions via
  `go run`, so they are not module dependencies.
- **Web**: React, strict TypeScript, Vite, React Router, Recharts for explorer
  charts, hand-built SVG gauges and sparklines, Radix UI primitives for dialogs
  and popovers, Tabler icons, self-hosted IBM Plex Sans Condensed and
  JetBrains Mono via `@fontsource` (OFL-1.1). All versions are pinned exactly in
  `package-lock.json`.
- TypeScript is pinned to **6.0.x**: typescript-eslint 8.76 supports
  `>=4.8.4 <6.1.0`, and the 7.x native compiler is not yet supported by the lint
  toolchain.

## Consequences

- One static `pulse-server` binary serves the API and dashboard on every target
  platform.
- `modernc.org/sqlite` is slower than the CGO driver for heavy write loads; the
  benchmark records real throughput so the trade-off is visible.
- Dependency updates arrive through Dependabot and are reviewed individually.
