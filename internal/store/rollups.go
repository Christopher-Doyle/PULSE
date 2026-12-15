package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// Bucket sizes in seconds.
const (
	BucketMinute = 60
	BucketHour   = 3600
)

// RollupWindow controls how far back each run recomputes buckets. Late
// samples (for example a buffered upload after an outage) are folded in as
// long as they arrive within the lookback.
type RollupWindow struct {
	MinuteLookback time.Duration
	HourLookback   time.Duration
}

// DefaultRollupWindow covers the agent's maximum buffer age with margin.
var DefaultRollupWindow = RollupWindow{MinuteLookback: 3 * time.Hour, HourLookback: 48 * time.Hour}

// RollupStats reports how many buckets were written.
type RollupStats struct {
	MinuteBuckets int64
	HourBuckets   int64
}

func floorTo(t time.Time, d time.Duration) time.Time { return t.UTC().Truncate(d) }

// Rollup recomputes 1-minute buckets from raw samples and 1-hour buckets
// from minute buckets. Buckets are recomputed in full (not incremented), so
// repeated runs are idempotent and the newest partial bucket converges.
func (s *Store) Rollup(ctx context.Context, now time.Time, w RollupWindow) (RollupStats, error) {
	var st RollupStats
	minFrom := ms(floorTo(now.Add(-w.MinuteLookback), time.Minute))
	hourFrom := ms(floorTo(now.Add(-w.HourLookback), time.Hour))
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		r, err := tx.ExecContext(ctx, `INSERT INTO metric_rollup (device_id, metric, bucket_size, bucket_start, avg, min, max, count)
			SELECT device_id, metric, 60, (observed_at / 60000) * 60000 AS b, avg(value), min(value), max(value), count(*)
			FROM metric_sample WHERE observed_at >= ?
			GROUP BY device_id, metric, b
			ON CONFLICT (device_id, metric, bucket_size, bucket_start) DO UPDATE SET
			avg = excluded.avg, min = excluded.min, max = excluded.max, count = excluded.count`, minFrom)
		if err != nil {
			return err
		}
		st.MinuteBuckets, _ = r.RowsAffected()
		r, err = tx.ExecContext(ctx, `INSERT INTO metric_rollup (device_id, metric, bucket_size, bucket_start, avg, min, max, count)
			SELECT device_id, metric, 3600, (bucket_start / 3600000) * 3600000 AS b,
			       sum(avg * count) / sum(count), min(min), max(max), sum(count)
			FROM metric_rollup WHERE bucket_size = 60 AND bucket_start >= ?
			GROUP BY device_id, metric, b
			ON CONFLICT (device_id, metric, bucket_size, bucket_start) DO UPDATE SET
			avg = excluded.avg, min = excluded.min, max = excluded.max, count = excluded.count`, hourFrom)
		if err != nil {
			return err
		}
		st.HourBuckets, _ = r.RowsAffected()
		return nil
	})
	return st, err
}

// QueryRollup returns buckets of the given size whose start is in [from, to).
func (s *Store) QueryRollup(ctx context.Context, deviceID, metric string, bucketSize int, from, to time.Time, limit int) ([]Point, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT bucket_start, avg, min, max, count FROM metric_rollup
		WHERE device_id = ? AND metric = ? AND bucket_size = ? AND bucket_start >= ? AND bucket_start < ?
		ORDER BY bucket_start LIMIT ?`, deviceID, metric, bucketSize, ms(from), ms(to), limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Point
	for rows.Next() {
		var p Point
		var b int64
		if err := rows.Scan(&b, &p.Avg, &p.Min, &p.Max, &p.Count); err != nil {
			return nil, err
		}
		p.T = fromMS(b)
		out = append(out, p)
	}
	if len(out) > limit {
		return nil, ErrTooManyPoints
	}
	return out, rows.Err()
}

// UptimeMinutes counts distinct minutes in [from, to) with data for metric
// on the device: a raw sample or a minute bucket. Minute buckets keep the
// count right when raw retention is shorter than the window; raw samples
// cover the minutes not yet rolled up.
func (s *Store) UptimeMinutes(ctx context.Context, deviceID, metric string, from, to time.Time) (int, error) {
	var n int
	err := s.r.QueryRowContext(ctx, `SELECT count(*) FROM (
		SELECT observed_at / 60000 FROM metric_sample
			WHERE device_id = ? AND metric = ? AND observed_at >= ? AND observed_at < ?
		UNION
		SELECT bucket_start / 60000 FROM metric_rollup
			WHERE device_id = ? AND metric = ? AND bucket_size = 60 AND bucket_start >= ? AND bucket_start < ?)`,
		deviceID, metric, ms(from), ms(to), deviceID, metric, ms(from), ms(to)).Scan(&n)
	return n, err
}

// InsertRollups writes precomputed buckets directly. The synthetic demo
// uses it to provide week-long history without generating raw samples.
// Rows go in multi-row statements, which is several times faster than one
// statement per row for bulk loads.
func (s *Store) InsertRollups(ctx context.Context, deviceID, metric string, bucketSize int, pts []Point) error {
	const perStmt = 400 // 8 parameters each, well under SQLite's limit
	return s.withTx(ctx, func(tx *sql.Tx) error {
		args := make([]any, 0, perStmt*8)
		for len(pts) > 0 {
			n := min(len(pts), perStmt)
			var b strings.Builder
			b.WriteString(`INSERT INTO metric_rollup (device_id, metric, bucket_size, bucket_start, avg, min, max, count) VALUES `)
			args = args[:0]
			for i, p := range pts[:n] {
				if i > 0 {
					b.WriteByte(',')
				}
				b.WriteString("(?, ?, ?, ?, ?, ?, ?, ?)")
				args = append(args, deviceID, metric, bucketSize, ms(p.T), p.Avg, p.Min, p.Max, p.Count)
			}
			b.WriteString(" ON CONFLICT DO NOTHING")
			if _, err := tx.ExecContext(ctx, b.String(), args...); err != nil {
				return err
			}
			pts = pts[n:]
		}
		return nil
	})
}
