# Requirements traceability

Each requirement ID comes from the design specification. Status values:
`planned`, `implemented`, `tested`, `verified`, `deferred`, `rejected`.

| ID | Pri | Requirement | Implementation | Tests | Status |
| --- | --- | --- | --- | --- | --- |
| PU-F01 | P0 | Sample CPU, memory and disk utilisation every 5 s by default | | | planned |
| PU-F02 | P0 | Probe configured HTTP health endpoints safely | | | planned |
| PU-F03 | P0 | Ingest signed/scoped metric batches with timestamp and sequence validation | `internal/ingest`, `internal/store/samples.go`, `POST /api/v1/ingest` | `internal/ingest/*_test.go`, `internal/server/server_test.go` (fixtures in `fixtures/batches`) | tested |
| PU-F04 | P0 | Live gauges, time-series history and last-seen state | Server side: `internal/stream` (SSE with replay), device views with heartbeat age and effective status. Dashboard UI pending. | `internal/stream/*_test.go`, `internal/server/server_test.go` | implemented (server) |
| PU-F05 | P0 | Threshold alerts with duration, hysteresis and cooldown | | | planned |
| PU-F06 | P0 | Persist metrics; query aggregated minute/hour buckets | `internal/store/rollups.go`, `internal/maintenance`, `GET /api/v1/metrics/query` | `internal/store/rollups_test.go`, `internal/server/server_test.go` | tested |
| PU-F07 | P0 | Controlled synthetic demo source that runs without the agent | `internal/demo`, `pulse-server demo` (separate `pulse-demo.db`) | `internal/demo/demo_test.go`; started and queried manually on 2026-12-15 | tested |
| PU-F08 | P0 | Export a time interval of metrics to CSV | `GET /api/v1/metrics/export` (`internal/server/handlers_export.go`) | `internal/server/server_test.go` (formula-injection guard, synthetic column) | tested |
| PU-F09 | P1 | App-specific counters via a documented JSON endpoint | | | planned |
| PU-N01 | P0 | No privileged process inspection, shell execution or remote control | | | planned |
| PU-N02 | P0 | Agent keeps sampling through a temporary server outage with a bounded buffer | | | planned |
| PU-N03 | P0 | Configurable retention and predictable, bounded disk use | `internal/store/retention.go`, `internal/settings`, `internal/maintenance` (quota gate) | `internal/store/*_test.go`, `internal/settings`, `internal/maintenance/worker_test.go` | implemented; projection constants not yet calibrated |

## Acceptance checklist

| Check | Status | Evidence |
| --- | --- | --- |
| A no-privilege local agent produces CPU/memory/disk metrics every 5 s | planned | |
| Stopping the server for 30 s buffers samples; recovery uploads them without duplicates | planned | |
| A sustained simulated CPU spike triggers one alert that clears only after the hysteresis rule | planned | |
| The live dashboard marks stale telemetry explicitly | planned | |
| A fresh clone launches self-contained demo mode without host permission changes | planned | |
