package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// SampleRow is one validated sample ready to store.
type SampleRow struct {
	Metric     string
	ObservedAt time.Time
	Seq        int64
	Value      float64
	LabelsJSON string
}

// CheckRow is one validated health-check result ready to store.
type CheckRow struct {
	ID         string
	TargetID   string
	ObservedAt time.Time
	Seq        int64
	Success    bool
	StatusCode *int
	LatencyMS  *int64
	Error      string
}

// BatchInput is everything one accepted ingest batch writes.
type BatchInput struct {
	DeviceID string
	BatchID  string
	Samples  []SampleRow
	Checks   []CheckRow
	Agent    *AgentStatus
	// ReceivedAt is the server arrival time; it becomes the heartbeat.
	ReceivedAt time.Time
	// Status is the device status derived from this heartbeat.
	Status string
}

// BatchResult reports how many items were new and which ones.
type BatchResult struct {
	Accepted   int
	Duplicates int
	// NewSamples and NewChecks are the rows actually inserted (for alert
	// evaluation and the live stream); duplicates are excluded.
	NewSamples []SampleRow
	NewChecks  []CheckRow
}

// InsertBatch stores a batch in one transaction. Samples already present
// under their idempotency key are counted as duplicates and left untouched,
// so an agent can safely resend a batch after an ambiguous failure.
func (s *Store) InsertBatch(ctx context.Context, in BatchInput) (BatchResult, error) {
	var res BatchResult
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		res = BatchResult{}
		ins, err := tx.PrepareContext(ctx, `INSERT INTO metric_sample (device_id, metric, observed_at, seq, value, labels_json)
			VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`)
		if err != nil {
			return err
		}
		defer ins.Close()
		for _, smp := range in.Samples {
			labels := smp.LabelsJSON
			if labels == "" {
				labels = "{}"
			}
			r, err := ins.ExecContext(ctx, in.DeviceID, smp.Metric, ms(smp.ObservedAt), smp.Seq, smp.Value, labels)
			if err != nil {
				return fmt.Errorf("insert sample: %w", err)
			}
			if n, _ := r.RowsAffected(); n == 1 {
				res.Accepted++
				res.NewSamples = append(res.NewSamples, smp)
			} else {
				res.Duplicates++
			}
		}
		for _, c := range in.Checks {
			// The target must belong to this device; otherwise nothing is inserted.
			r, err := tx.ExecContext(ctx, `INSERT INTO health_check (id, target_id, observed_at, seq, success, status_code, latency_ms, error)
				SELECT ?, ?, ?, ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM service_target WHERE id = ? AND device_id = ?)
				ON CONFLICT DO NOTHING`,
				c.ID, c.TargetID, ms(c.ObservedAt), c.Seq, boolInt(c.Success), c.StatusCode, c.LatencyMS, c.Error, c.TargetID, in.DeviceID)
			if err != nil {
				return fmt.Errorf("insert health check: %w", err)
			}
			if n, _ := r.RowsAffected(); n == 1 {
				res.Accepted++
				res.NewChecks = append(res.NewChecks, c)
			} else {
				res.Duplicates++
			}
		}
		recv := ms(in.ReceivedAt)
		if _, err := tx.ExecContext(ctx, `UPDATE device SET last_seen = max(coalesce(last_seen, 0), ?), status = ? WHERE id = ?`,
			recv, in.Status, in.DeviceID); err != nil {
			return err
		}
		if a := in.Agent; a != nil {
			var started any
			if a.StartedAt != nil {
				started = ms(*a.StartedAt)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO agent_status (device_id, buffer_depth, dropped_samples, send_errors, agent_version, reported_state, started_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (device_id) DO UPDATE SET buffer_depth = excluded.buffer_depth, dropped_samples = excluded.dropped_samples,
				send_errors = excluded.send_errors, agent_version = excluded.agent_version, reported_state = excluded.reported_state,
				started_at = excluded.started_at, updated_at = excluded.updated_at`,
				in.DeviceID, a.BufferDepth, a.DroppedSamples, a.SendErrors, a.AgentVersion, a.ReportedState, started, recv); err != nil {
				return err
			}
		}
		if in.BatchID != "" {
			if _, err := tx.ExecContext(ctx, `INSERT INTO ingest_batch (device_id, batch_id, received_at, accepted, duplicates)
				VALUES (?, ?, ?, ?, ?) ON CONFLICT (device_id, batch_id) DO UPDATE SET
				accepted = ingest_batch.accepted + excluded.accepted,
				duplicates = ingest_batch.duplicates + excluded.duplicates,
				received_at = excluded.received_at`,
				in.DeviceID, in.BatchID, recv, res.Accepted, res.Duplicates); err != nil {
				return err
			}
		}
		return nil
	})
	return res, err
}

// LatestValue is the newest stored sample of one metric.
type LatestValue struct {
	Value      float64
	ObservedAt time.Time
}

// LatestValues returns the newest sample of each metric for a device.
// Metrics with no stored sample are absent from the map (never zero).
func (s *Store) LatestValues(ctx context.Context, deviceID string, metricNames []string) (map[string]LatestValue, error) {
	out := make(map[string]LatestValue, len(metricNames))
	for _, m := range metricNames {
		var v float64
		var at int64
		err := s.r.QueryRowContext(ctx, `SELECT value, observed_at FROM metric_sample
			WHERE device_id = ? AND metric = ? ORDER BY observed_at DESC, seq DESC LIMIT 1`, deviceID, m).Scan(&v, &at)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[m] = LatestValue{Value: v, ObservedAt: fromMS(at)}
	}
	return out, nil
}

// Point is one value in a series. Raw samples have Count 1 and
// Avg = Min = Max.
type Point struct {
	T     time.Time
	Avg   float64
	Min   float64
	Max   float64
	Count int64
}

// ErrTooManyPoints means the query would exceed the point cap.
var ErrTooManyPoints = errors.New("store: query matches too many points")

// QueryRaw returns raw samples in [from, to) in time order, failing with
// ErrTooManyPoints if more than limit rows match.
func (s *Store) QueryRaw(ctx context.Context, deviceID, metric string, from, to time.Time, limit int) ([]Point, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT observed_at, value FROM metric_sample
		WHERE device_id = ? AND metric = ? AND observed_at >= ? AND observed_at < ?
		ORDER BY observed_at, seq LIMIT ?`, deviceID, metric, ms(from), ms(to), limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Point
	for rows.Next() {
		var at int64
		var v float64
		if err := rows.Scan(&at, &v); err != nil {
			return nil, err
		}
		out = append(out, Point{T: fromMS(at), Avg: v, Min: v, Max: v, Count: 1})
	}
	if len(out) > limit {
		return nil, ErrTooManyPoints
	}
	return out, rows.Err()
}

// FirstSampleAfter returns the time of the first sample of metric at or
// after t, or ErrNotFound.
func (s *Store) FirstSampleAfter(ctx context.Context, deviceID, metric string, t time.Time) (time.Time, error) {
	var at int64
	err := s.r.QueryRowContext(ctx, `SELECT observed_at FROM metric_sample WHERE device_id = ? AND metric = ? AND observed_at >= ?
		ORDER BY observed_at LIMIT 1`, deviceID, metric, ms(t)).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, ErrNotFound
	}
	return fromMS(at), err
}
