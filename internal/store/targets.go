package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/metrics"
)

// MetricDefinitions returns the allowlist from the database.
func (s *Store) MetricDefinitions(ctx context.Context) ([]metrics.Definition, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT name, unit, type, description, min_value, max_value FROM metric_definition ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []metrics.Definition
	for rows.Next() {
		var d metrics.Definition
		var lo, hi sql.NullFloat64
		if err := rows.Scan(&d.Name, &d.Unit, &d.Type, &d.Description, &lo, &hi); err != nil {
			return nil, err
		}
		if lo.Valid {
			d.Min = &lo.Float64
		}
		if hi.Valid {
			d.Max = &hi.Float64
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Target is an HTTP health-check target probed by one device's agent.
type Target struct {
	ID         string
	DeviceID   string
	Name       string
	URL        string
	Enabled    bool
	TimeoutMS  int
	AllowLocal bool
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

const targetCols = `id, device_id, name, url, enabled, timeout_ms, allow_local, created_at, updated_at`

func scanTarget(row interface{ Scan(...any) error }) (Target, error) {
	var t Target
	var en, local int
	var c, u int64
	err := row.Scan(&t.ID, &t.DeviceID, &t.Name, &t.URL, &en, &t.TimeoutMS, &local, &c, &u)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	t.Enabled, t.AllowLocal, t.CreatedAt, t.UpdatedAt = en == 1, local == 1, fromMS(c), fromMS(u)
	return t, err
}

// UpsertTarget creates or replaces a target; created reports which.
// A URL already used by another target on the same device is a conflict.
func (s *Store) UpsertTarget(ctx context.Context, t Target) (created bool, err error) {
	now := ms(s.now())
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM service_target WHERE id = ?`, t.ID).Scan(&exists); err != nil {
			return err
		}
		created = exists == 0
		var err error
		if created {
			_, err = tx.ExecContext(ctx, `INSERT INTO service_target (id, device_id, name, url, enabled, timeout_ms, allow_local, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				t.ID, t.DeviceID, t.Name, t.URL, boolInt(t.Enabled), t.TimeoutMS, boolInt(t.AllowLocal), now, now)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE service_target SET device_id = ?, name = ?, url = ?, enabled = ?, timeout_ms = ?,
				allow_local = ?, updated_at = ? WHERE id = ?`,
				t.DeviceID, t.Name, t.URL, boolInt(t.Enabled), t.TimeoutMS, boolInt(t.AllowLocal), now, t.ID)
		}
		if err != nil && strings.Contains(err.Error(), "UNIQUE") {
			return ErrConflict
		}
		return err
	})
	return created, err
}

// GetTarget returns one target.
func (s *Store) GetTarget(ctx context.Context, id string) (Target, error) {
	return scanTarget(s.r.QueryRowContext(ctx, `SELECT `+targetCols+` FROM service_target WHERE id = ?`, id))
}

// ListTargets returns targets, optionally only one device's.
func (s *Store) ListTargets(ctx context.Context, deviceID string) ([]Target, error) {
	q := `SELECT ` + targetCols + ` FROM service_target`
	var args []any
	if deviceID != "" {
		q += ` WHERE device_id = ?`
		args = append(args, deviceID)
	}
	rows, err := s.r.QueryContext(ctx, q+` ORDER BY name COLLATE NOCASE, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Target
	for rows.Next() {
		t, err := scanTarget(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteTarget removes a target and its check history.
func (s *Store) DeleteTarget(ctx context.Context, id string) error {
	r, err := s.w.ExecContext(ctx, `DELETE FROM service_target WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Check is a stored health-check result.
type Check struct {
	ID         string
	TargetID   string
	ObservedAt time.Time
	Success    bool
	StatusCode *int
	LatencyMS  *int64
	Error      string
}

// RecentChecks returns a target's newest checks first.
func (s *Store) RecentChecks(ctx context.Context, targetID string, limit int) ([]Check, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT id, target_id, observed_at, success, status_code, latency_ms, error
		FROM health_check WHERE target_id = ? ORDER BY observed_at DESC, seq DESC LIMIT ?`, targetID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Check
	for rows.Next() {
		var c Check
		var at int64
		var ok int
		var code, lat sql.NullInt64
		if err := rows.Scan(&c.ID, &c.TargetID, &at, &ok, &code, &lat, &c.Error); err != nil {
			return nil, err
		}
		c.ObservedAt, c.Success = fromMS(at), ok == 1
		if code.Valid {
			v := int(code.Int64)
			c.StatusCode = &v
		}
		if lat.Valid {
			c.LatencyMS = &lat.Int64
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CheckSummary aggregates a target's recent health.
type CheckSummary struct {
	ConsecutiveFailures int
	Total1h, Success1h  int
}

// SummarizeChecks counts consecutive failures (newest first, up to 1000)
// and the success ratio over the last hour.
func (s *Store) SummarizeChecks(ctx context.Context, targetID string, now time.Time) (CheckSummary, error) {
	var sum CheckSummary
	rows, err := s.r.QueryContext(ctx, `SELECT success FROM health_check WHERE target_id = ? ORDER BY observed_at DESC, seq DESC LIMIT 1000`, targetID)
	if err != nil {
		return sum, err
	}
	for rows.Next() {
		var ok int
		if err := rows.Scan(&ok); err != nil {
			rows.Close()
			return sum, err
		}
		if ok == 1 {
			break
		}
		sum.ConsecutiveFailures++
	}
	rows.Close()
	err = s.r.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(success), 0) FROM health_check WHERE target_id = ? AND observed_at >= ?`,
		targetID, ms(now.Add(-time.Hour))).Scan(&sum.Total1h, &sum.Success1h)
	return sum, err
}
