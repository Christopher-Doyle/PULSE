# Benchmark

What it costs to run PULSE for a small fleet, measured on one laptop. The
figures below come from the runs described here and nothing else; the raw
result file of each run is reproduced by the commands at the end.

## Summary

Ten simulated devices at the default settings (7 metrics every 5 s, one batch
every 10 s) plus one real `pulse-agent`, against one `pulse-server`, for 30
minutes in real time:

| Measure | Result |
| --- | --- |
| Samples accepted | 25,200 of 25,200 from the simulated devices (0 errors), plus the real agent's |
| `pulse-server` CPU | 1.05 % of one core on average (19.0 CPU-seconds in 30 min); peak sample 118.75 % |
| `pulse-server` memory (working set) | 17.0 MiB average, 43.6 MiB peak |
| `pulse-agent` CPU | 0.14 % of one core on average (2.6 CPU-seconds in 30 min); peak sample 7.81 % |
| `pulse-agent` memory (working set) | 2.9 MiB average, 7.4 MiB peak |
| Ingest latency, per batch | p50 7.4 ms, p95 489 ms, p99 4.6 s, max 10.7 s |
| Data directory after 30 min | 13.0 MB (7.8 MB database, 5.2 MB write-ahead log) |

The typical request is fast; the tail is not. Section
[Latency stalls](#latency-stalls) explains what is known about it. The memory
figures are Windows working sets, which Windows trims when memory is short,
as it was during this run, so they understate what the processes would use on
an idle machine (two 20× runs recorded 28–29 MiB for the server).

## Method

`scripts/benchmark.ps1` (or `scripts/benchmark.sh`, or `make benchmark`):

1. Builds `pulse-server`, `pulse-agent` and the test tool `tools/loadgen`.
2. Starts `pulse-server serve` on port 4322 with a fresh data directory
   (`bin/benchmark/data`) and `LOG_LEVEL=warn`.
3. `loadgen` completes the owner setup, then registers and starts one real
   `pulse-agent` (label `bench-agent`, default settings, never
   time-compressed), then registers the simulated devices.
4. Each simulated device sends exactly what the agent sends at the default
   settings: two 5-second intervals of the 7 built-in metrics
   (`cpu.utilisation`, `memory.utilisation`, `memory.used`, `memory.total`,
   `disk.utilisation`, `disk.used`, `disk.total`) per batch, every 10 s,
   through the agent's own HTTP client, with its own agent token. Values
   follow the synthetic demo models, and devices are staggered across the
   10-second window as real agents are.
5. Once a second, `loadgen` samples the CPU time and working set of the
   server and agent processes (gopsutil). It records the round-trip time of
   every batch and lists every batch over 250 ms with its time offset.
6. The result is written to `bin/benchmark/result.json`.

With `-Speed` above 1 the simulated timeline is compressed: batches are sent
faster and stamped with simulated times ending at the real "now". The real
agent always runs in real time. A 20× run sends the same 25,200 samples in
about 95 s, i.e. 20 times the real request rate; it is a stress test of
ingest, not a picture of steady-state cost.

Everything runs on one machine over loopback: no network latency, and the
load generator competes with the server for the same CPU and memory.

## Machine and conditions

| | |
| --- | --- |
| CPU | 13th Gen Intel Core i5-1335U (10 cores, 12 threads) |
| Memory | 7.6 GiB |
| Disk | NVMe, Intel SSDPEKNU512GZ |
| OS | Windows 11 Home Single Language 10.0.26300 |
| Go | 1.27.5 (`CGO_ENABLED=0`, pure-Go SQLite) |
| Build measured | `200dd41` (`pulse-server version` and `pulse-agent version`) |
| Real-time run | 2026-12-15, 18:01–18:31 UTC |

The machine was not idle. Another, unrelated build session was running
throughout, and free physical memory was about 0.2 GiB of 7.6 GiB during the
runs. Right after the real-time run it measured 0.1 GiB free, 22.1 of
24.7 GiB committed, and 24,000–44,000 pages/s of paging (three one-second
samples of `\Memory\Pages/sec`). Microsoft Defender real-time protection was
reported off. The results should be read as what PULSE does on a busy,
memory-starved laptop, not as best-case numbers.

## Results

### Real time, 30 minutes

The summary table above. Of 1,800 batches, 143 took over 250 ms. They were
not spread evenly: 37 came between 12 and 13 minutes into the run and 15 in
the minute after, with smaller bursts 7, 20 and 27–30 minutes in (9–14 each).
The other 13 minutes that had any slow batch had one to five, and ten
minutes had none.

### Compressed 20×, five runs

Five runs of the same workload at 20× speed, same build configuration as
above (default SQLite autocheckpoint), from the checkpoint experiment below.
The real agent was not running in these:

| Run | p50 | p95 | p99 | Max | Server CPU, average of one core |
| --- | --- | --- | --- | --- | --- |
| 1 | 4.2 ms | 42.5 ms | 205 ms | 1.48 s | 11.9 % |
| 2 | 3.9 ms | 39.0 ms | 186 ms | 0.47 s | 9.2 % |
| 3 | 3.2 ms | 152.6 ms | 869 ms | 3.35 s | 9.6 % |
| 4 | 3.2 ms | 37.3 ms | 431 ms | 1.67 s | 8.2 % |
| 5 | 5.6 ms | 477.5 ms | 3,123 ms | 6.57 s | 12.2 % |

All five accepted 25,200 of 25,200 samples with no errors. Two separate 20×
runs that also sampled memory recorded a server working set of 28.1 and
28.8 MiB on average and 39.0 and 50.6 MiB at peak.

## Latency stalls

In every run most batches complete in a few milliseconds, but some stall for
seconds. The stalls have a clear shape: in the real-time run, batches due at
t = 747, 749, 750, 751, 752, 753 and 754 s took 10.7, 8.6, 6.6, 5.0, 4.0, 3.3
and 2.6 s, so all of them completed between t = 756 and 758 s. Something held
every request for up to ten seconds at once, rather than individual requests
being slow.

What was tried and ruled out:

- **The once-a-minute rollup.** It runs every minute, while the long stalls
  fall in a few minutes only.
- **SQLite checkpointing.** An A/B test (five alternating pairs at 20×)
  compared the default autocheckpoint with passive checkpoints from a
  separate connection, a larger autocheckpoint threshold and a WAL size
  limit. p95 for the default was 42, 39, 153, 37 and 478 ms; for the
  alternative 541, 7, 242, 72 and 11 ms. Neither was consistently better, so
  the change was not kept.

What fits the evidence is the machine itself: with 0.1–0.2 GiB of free memory
and tens of thousands of pages per second of paging, the server (and the load
generator measuring it) can be paged out and frozen as a whole. This has not
been proven: no run was made on an idle machine with the same build. Until it
is, treat the p95 and p99 figures as an upper bound for this hardware under
memory pressure. The agent buffers through such pauses (5,000 samples, about
40 minutes at the defaults), and no sample was lost or refused in any run.

## Storage cost per row

Measured with SQLite's `dbstat` on a database filled by the benchmark, data
pages only:

| Row | Bytes |
| --- | --- |
| Raw sample | 239 |
| Rollup row (minute or hour) | 252 |
| Service-check result | 225 |
| Ingest batch record | about 205 per batch (about 15 per sample at 14 samples a batch) |

The dashboard's storage projection (Settings) uses slightly rounded figures
(255, 250 and 225 bytes) and counts one check result every 30 s per enabled
check.

## Reproducing

Real time, 30 minutes, 10 devices (about 31 minutes):

```powershell
.\scripts\benchmark.ps1 -Speed 1 -Duration 30m
```

Compressed 20× (about 2 minutes):

```powershell
.\scripts\benchmark.ps1
```

On Linux or macOS: `./scripts/benchmark.sh` or `make benchmark`, with the same
options as environment variables (see the script). Port 4322 must be free.
The result is `bin/benchmark/result.json`; record the machine and what else
was running alongside it.
