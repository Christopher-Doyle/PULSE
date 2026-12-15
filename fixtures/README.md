# Fixtures

Fabricated ingest batches used by automated tests. All device IDs, batch IDs
and values are synthetic. Timestamps are fixed; tests set the server clock to
**2026-12-22T12:00:30Z** so the fixtures are within the accepted time window.

| File | Purpose | Expected result |
| --- | --- | --- |
| `batches/valid.json` | Six samples (CPU, memory, disk at two instants) with agent status | 202, accepted 6 |
| `batches/duplicate.json` | The same samples under a new batch ID (a retry) | 202, accepted 0, duplicates 6 after `valid.json` |
| `batches/future_dated.json` | One sample 4.5 minutes ahead of the server clock | 422, `samples[0].observed_at` |
| `batches/oversized.json` | 101 samples, one over the batch cap | 413 |
| `batches/bad_metric_name.json` | A metric outside the allowlist (`process.cmdline`) | 422, `samples[0].name`; nothing stored |

A batch with any invalid sample is rejected as a whole, so a client never has
to guess which part was stored.
