package store

import (
	"context"
	"time"
)

// Retention is how long each tier of data is kept.
type Retention struct {
	RawHours   int
	MinuteDays int
	HourDays   int
}

// Horizon is the oldest observed_at the server will accept: data older than
// raw retention would be purged immediately, so it is refused at ingest.
func (r Retention) Horizon(now time.Time) time.Time {
	return now.Add(-time.Duration(r.RawHours) * time.Hour)
}

// PurgeStats reports rows removed per table.
type PurgeStats struct {
	Samples      int64
	MinuteRollup int64
	HourRollup   int64
	HealthChecks int64
	Alerts       int64
	Other        int64
}

// Total is the number of rows removed across all tables.
func (p PurgeStats) Total() int64 {
	return p.Samples + p.MinuteRollup + p.HourRollup + p.HealthChecks + p.Alerts + p.Other
}

// purgeChunk bounds each delete so the writer lock is held briefly.
const purgeChunk = 5000

func (s *Store) chunkedDelete(ctx context.Context, query string, args ...any) (int64, error) {
	var total int64
	for {
		r, err := s.w.ExecContext(ctx, query, append(args, purgeChunk)...)
		if err != nil {
			return total, err
		}
		n, _ := r.RowsAffected()
		total += n
		if n < purgeChunk {
			return total, nil
		}
		if err := ctx.Err(); err != nil {
			return total, err
		}
	}
}

// Purge deletes data older than the retention policy. Raw samples follow
// RawHours, minute buckets and health checks MinuteDays, hour buckets and
// resolved alerts HourDays. Expired sessions and registration tokens go too.
func (s *Store) Purge(ctx context.Context, now time.Time, r Retention) (PurgeStats, error) {
	var st PurgeStats
	var err error
	rawCut := ms(now.Add(-time.Duration(r.RawHours) * time.Hour))
	minCut := ms(now.Add(-time.Duration(r.MinuteDays) * 24 * time.Hour))
	hourCut := ms(now.Add(-time.Duration(r.HourDays) * 24 * time.Hour))

	if st.Samples, err = s.chunkedDelete(ctx, `DELETE FROM metric_sample WHERE (device_id, metric, observed_at, seq) IN
		(SELECT device_id, metric, observed_at, seq FROM metric_sample WHERE observed_at < ? LIMIT ?)`, rawCut); err != nil {
		return st, err
	}
	if st.MinuteRollup, err = s.chunkedDelete(ctx, `DELETE FROM metric_rollup WHERE (device_id, metric, bucket_size, bucket_start) IN
		(SELECT device_id, metric, bucket_size, bucket_start FROM metric_rollup WHERE bucket_size = 60 AND bucket_start < ? LIMIT ?)`, minCut); err != nil {
		return st, err
	}
	if st.HourRollup, err = s.chunkedDelete(ctx, `DELETE FROM metric_rollup WHERE (device_id, metric, bucket_size, bucket_start) IN
		(SELECT device_id, metric, bucket_size, bucket_start FROM metric_rollup WHERE bucket_size = 3600 AND bucket_start < ? LIMIT ?)`, hourCut); err != nil {
		return st, err
	}
	if st.HealthChecks, err = s.chunkedDelete(ctx, `DELETE FROM health_check WHERE id IN
		(SELECT id FROM health_check WHERE observed_at < ? LIMIT ?)`, minCut); err != nil {
		return st, err
	}
	if st.Alerts, err = s.chunkedDelete(ctx, `DELETE FROM alert WHERE id IN
		(SELECT id FROM alert WHERE state = 'resolved' AND ended_at < ? LIMIT ?)`, hourCut); err != nil {
		return st, err
	}
	nowMS := ms(now)
	for _, q := range []struct {
		sql string
		arg int64
	}{
		{`DELETE FROM session WHERE rowid IN (SELECT rowid FROM session WHERE expires_at < ? LIMIT ?)`, nowMS},
		{`DELETE FROM registration_token WHERE rowid IN (SELECT rowid FROM registration_token WHERE expires_at < ? AND used_at IS NULL LIMIT ?)`, nowMS},
		{`DELETE FROM ingest_batch WHERE rowid IN (SELECT rowid FROM ingest_batch WHERE received_at < ? LIMIT ?)`, rawCut},
		{`DELETE FROM audit_event WHERE id IN (SELECT id FROM audit_event WHERE at < ? LIMIT ?)`, hourCut},
	} {
		n, err := s.chunkedDelete(ctx, q.sql, q.arg)
		if err != nil {
			return st, err
		}
		st.Other += n
	}
	return st, nil
}

// PurgeAllMetrics deletes every sample, rollup and health check (the
// owner's typed-confirmation "purge data" action). Devices, rules and
// targets are kept.
func (s *Store) PurgeAllMetrics(ctx context.Context) (PurgeStats, error) {
	var st PurgeStats
	var err error
	if st.Samples, err = s.chunkedDelete(ctx, `DELETE FROM metric_sample WHERE (device_id, metric, observed_at, seq) IN
		(SELECT device_id, metric, observed_at, seq FROM metric_sample WHERE observed_at >= ? LIMIT ?)`, int64(-1<<62)); err != nil {
		return st, err
	}
	if st.MinuteRollup, err = s.chunkedDelete(ctx, `DELETE FROM metric_rollup WHERE (device_id, metric, bucket_size, bucket_start) IN
		(SELECT device_id, metric, bucket_size, bucket_start FROM metric_rollup WHERE bucket_start >= ? LIMIT ?)`, int64(-1<<62)); err != nil {
		return st, err
	}
	st.HealthChecks, err = s.chunkedDelete(ctx, `DELETE FROM health_check WHERE id IN (SELECT id FROM health_check WHERE observed_at >= ? LIMIT ?)`, int64(-1<<62))
	return st, err
}

// StorageStats describes database size and row counts.
type StorageStats struct {
	// FileBytes is the allocated database size; UsedBytes excludes free pages
	// that SQLite will reuse.
	FileBytes    int64
	UsedBytes    int64
	RawSamples   int64
	Rollups      int64
	HealthChecks int64
}

// Storage reports current database usage.
func (s *Store) Storage(ctx context.Context) (StorageStats, error) {
	var st StorageStats
	var pages, free, size int64
	if err := s.r.QueryRowContext(ctx, `SELECT page_count, freelist_count, page_size FROM pragma_page_count(), pragma_freelist_count(), pragma_page_size()`).
		Scan(&pages, &free, &size); err != nil {
		return st, err
	}
	st.FileBytes, st.UsedBytes = pages*size, (pages-free)*size
	err := s.r.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM metric_sample), (SELECT count(*) FROM metric_rollup), (SELECT count(*) FROM health_check)`).
		Scan(&st.RawSamples, &st.Rollups, &st.HealthChecks)
	return st, err
}
