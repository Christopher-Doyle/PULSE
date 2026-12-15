package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// AlertRule is a threshold rule. A nil DeviceID applies to every device.
type AlertRule struct {
	ID               string
	Name             string
	DeviceID         *string
	Metric           string
	Op               string
	Threshold        float64
	DurationSec      int
	ClearThreshold   float64
	ClearDurationSec int
	CooldownSec      int
	Enabled          bool
	Version          int
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

const ruleCols = `id, name, device_id, metric, op, threshold, duration_sec, clear_threshold,
	clear_duration_sec, cooldown_sec, enabled, version, created_at, updated_at`

func scanRule(row interface{ Scan(...any) error }) (AlertRule, error) {
	var r AlertRule
	var dev sql.NullString
	var en int
	var c, u int64
	err := row.Scan(&r.ID, &r.Name, &dev, &r.Metric, &r.Op, &r.Threshold, &r.DurationSec, &r.ClearThreshold,
		&r.ClearDurationSec, &r.CooldownSec, &en, &r.Version, &c, &u)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if dev.Valid {
		r.DeviceID = &dev.String
	}
	r.Enabled = en == 1
	r.CreatedAt, r.UpdatedAt = fromMS(c), fromMS(u)
	return r, err
}

// ListAlertRules returns every rule, oldest first.
func (s *Store) ListAlertRules(ctx context.Context) ([]AlertRule, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT `+ruleCols+` FROM alert_rule ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AlertRule
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetAlertRule returns one rule.
func (s *Store) GetAlertRule(ctx context.Context, id string) (AlertRule, error) {
	return scanRule(s.r.QueryRowContext(ctx, `SELECT `+ruleCols+` FROM alert_rule WHERE id = ?`, id))
}

// PutAlertRule creates the rule when expectedVersion is 0 and no rule has
// that ID, or updates it when expectedVersion matches the stored version.
// Any other combination is ErrConflict, so two editors cannot silently
// overwrite each other. Changing a rule resets its evaluator state; open
// alerts keep the snapshot of the rule they fired under.
func (s *Store) PutAlertRule(ctx context.Context, r AlertRule, expectedVersion int, now time.Time) (AlertRule, error) {
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var cur int
		err := tx.QueryRowContext(ctx, `SELECT version FROM alert_rule WHERE id = ?`, r.ID).Scan(&cur)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if expectedVersion != 0 {
				return ErrNotFound
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO alert_rule (`+ruleCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)`,
				r.ID, r.Name, r.DeviceID, r.Metric, r.Op, r.Threshold, r.DurationSec, r.ClearThreshold,
				r.ClearDurationSec, r.CooldownSec, boolInt(r.Enabled), ms(now), ms(now))
			return err
		case err != nil:
			return err
		case cur != expectedVersion:
			return ErrConflict
		}
		if _, err := tx.ExecContext(ctx, `UPDATE alert_rule SET name = ?, device_id = ?, metric = ?, op = ?, threshold = ?,
			duration_sec = ?, clear_threshold = ?, clear_duration_sec = ?, cooldown_sec = ?, enabled = ?,
			version = version + 1, updated_at = ? WHERE id = ?`,
			r.Name, r.DeviceID, r.Metric, r.Op, r.Threshold, r.DurationSec, r.ClearThreshold, r.ClearDurationSec,
			r.CooldownSec, boolInt(r.Enabled), ms(now), r.ID); err != nil {
			return err
		}
		// Keep the alert link and cooldown so an open alert can still be
		// resolved, but restart any pending breach under the new rule.
		_, err = tx.ExecContext(ctx, `UPDATE alert_rule_state SET phase = 'ok', phase_since = NULL, started_at = NULL
			WHERE rule_id = ? AND phase = 'pending'`, r.ID)
		return err
	})
	if err != nil {
		if strings.Contains(err.Error(), "FOREIGN KEY") {
			return AlertRule{}, ErrNotFound
		}
		return AlertRule{}, err
	}
	return s.GetAlertRule(ctx, r.ID)
}

// DeleteAlertRule removes a rule with its state and alert history.
func (s *Store) DeleteAlertRule(ctx context.Context, id string) error {
	res, err := s.w.ExecContext(ctx, `DELETE FROM alert_rule WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RuleState is the durable evaluator state of one (rule, device) pair.
type RuleState struct {
	RuleID         string
	DeviceID       string
	Phase          string
	PhaseSince     *time.Time
	StartedAt      *time.Time
	LastObservedAt *time.Time
	CooldownUntil  *time.Time
	AlertID        *string
	Peak           *float64
	Last           *float64
}

// LoadRuleStates returns every stored evaluator state.
func (s *Store) LoadRuleStates(ctx context.Context) ([]RuleState, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT rule_id, device_id, phase, phase_since, started_at, last_observed_at,
		cooldown_until, alert_id, peak_value, last_value FROM alert_rule_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RuleState
	for rows.Next() {
		var st RuleState
		var since, started, last, cool sql.NullInt64
		var alert sql.NullString
		var peak, lastV sql.NullFloat64
		if err := rows.Scan(&st.RuleID, &st.DeviceID, &st.Phase, &since, &started, &last, &cool, &alert, &peak, &lastV); err != nil {
			return nil, err
		}
		st.PhaseSince, st.StartedAt, st.LastObservedAt, st.CooldownUntil = nullMS(since), nullMS(started), nullMS(last), nullMS(cool)
		if alert.Valid {
			st.AlertID = &alert.String
		}
		if peak.Valid {
			st.Peak = &peak.Float64
		}
		if lastV.Valid {
			st.Last = &lastV.Float64
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// AlertEvent is one entry on an alert's timeline.
type AlertEvent struct {
	From string
	To   string
	At   time.Time
	// Value is the observation that caused the transition, when known.
	Value *float64
}

// AlertChange is everything one evaluation step changed for a (rule, device)
// pair: its new state and, when an alert is involved, the alert row and the
// timeline entries to append.
type AlertChange struct {
	State RuleState
	// Alert is set when the step opened or updated an alert.
	Alert  *Alert
	Insert bool
	Events []AlertEvent
}

// Alert is a stored alert.
type Alert struct {
	ID             string
	RuleID         string
	DeviceID       string
	State          string
	StartedAt      time.Time
	FiredAt        *time.Time
	EndedAt        *time.Time
	LastObservedAt time.Time
	LastValue      *float64
	PeakValue      *float64
	RuleSnapshot   string
	AcknowledgedAt *time.Time
	AcknowledgedBy *string
	// DeviceLabel and DeviceSynthetic are filled in by queries.
	DeviceLabel     string
	DeviceSynthetic bool
}

func msPtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return ms(*t)
}

// ApplyAlertChanges stores evaluation results atomically.
func (s *Store) ApplyAlertChanges(ctx context.Context, changes []AlertChange) error {
	if len(changes) == 0 {
		return nil
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		for _, c := range changes {
			if a := c.Alert; a != nil {
				if c.Insert {
					if _, err := tx.ExecContext(ctx, `INSERT INTO alert (id, rule_id, device_id, state, started_at, fired_at, ended_at,
						last_observed_at, last_value, peak_value, rule_snapshot) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
						a.ID, a.RuleID, a.DeviceID, a.State, ms(a.StartedAt), msPtr(a.FiredAt), msPtr(a.EndedAt),
						ms(a.LastObservedAt), a.LastValue, a.PeakValue, a.RuleSnapshot); err != nil {
						return err
					}
				} else if _, err := tx.ExecContext(ctx, `UPDATE alert SET state = ?, ended_at = ?, last_observed_at = ?,
					last_value = ?, peak_value = ? WHERE id = ?`,
					a.State, msPtr(a.EndedAt), ms(a.LastObservedAt), a.LastValue, a.PeakValue, a.ID); err != nil {
					return err
				}
				for _, e := range c.Events {
					var from any
					if e.From != "" {
						from = e.From
					}
					if _, err := tx.ExecContext(ctx, `INSERT INTO alert_event (alert_id, from_state, to_state, at, value) VALUES (?, ?, ?, ?, ?)`,
						a.ID, from, e.To, ms(e.At), e.Value); err != nil {
						return err
					}
				}
			}
			st := c.State
			if _, err := tx.ExecContext(ctx, `INSERT INTO alert_rule_state (rule_id, device_id, phase, phase_since, started_at,
				last_observed_at, cooldown_until, alert_id, peak_value, last_value) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (rule_id, device_id) DO UPDATE SET phase = excluded.phase, phase_since = excluded.phase_since,
				started_at = excluded.started_at, last_observed_at = excluded.last_observed_at,
				cooldown_until = excluded.cooldown_until, alert_id = excluded.alert_id,
				peak_value = excluded.peak_value, last_value = excluded.last_value`,
				st.RuleID, st.DeviceID, st.Phase, msPtr(st.PhaseSince), msPtr(st.StartedAt), msPtr(st.LastObservedAt),
				msPtr(st.CooldownUntil), st.AlertID, st.Peak, st.Last); err != nil {
				return err
			}
		}
		return nil
	})
}

const alertCols = `a.id, a.rule_id, a.device_id, a.state, a.started_at, a.fired_at, a.ended_at, a.last_observed_at,
	a.last_value, a.peak_value, a.rule_snapshot, a.acknowledged_at, a.acknowledged_by, d.label, d.synthetic`

func scanAlert(row interface{ Scan(...any) error }) (Alert, error) {
	var a Alert
	var started, last int64
	var fired, ended, acked sql.NullInt64
	var lastV, peak sql.NullFloat64
	var by sql.NullString
	var synth int
	err := row.Scan(&a.ID, &a.RuleID, &a.DeviceID, &a.State, &started, &fired, &ended, &last,
		&lastV, &peak, &a.RuleSnapshot, &acked, &by, &a.DeviceLabel, &synth)
	a.DeviceSynthetic = synth == 1
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	a.StartedAt, a.LastObservedAt = fromMS(started), fromMS(last)
	a.FiredAt, a.EndedAt, a.AcknowledgedAt = nullMS(fired), nullMS(ended), nullMS(acked)
	if lastV.Valid {
		a.LastValue = &lastV.Float64
	}
	if peak.Valid {
		a.PeakValue = &peak.Float64
	}
	if by.Valid {
		a.AcknowledgedBy = &by.String
	}
	return a, err
}

// AlertFilter narrows ListAlerts. Empty fields match everything.
type AlertFilter struct {
	States   []string
	DeviceID string
	Limit    int
}

// ListAlerts returns alerts, open ones first, then newest first.
func (s *Store) ListAlerts(ctx context.Context, f AlertFilter) ([]Alert, error) {
	q := `SELECT ` + alertCols + ` FROM alert a JOIN device d ON d.id = a.device_id WHERE 1 = 1`
	var args []any
	if len(f.States) > 0 {
		q += ` AND a.state IN (?` + strings.Repeat(", ?", len(f.States)-1) + `)`
		for _, st := range f.States {
			args = append(args, st)
		}
	}
	if f.DeviceID != "" {
		q += ` AND a.device_id = ?`
		args = append(args, f.DeviceID)
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q += ` ORDER BY (a.state = 'resolved'), a.started_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Alert
	for rows.Next() {
		a, err := scanAlert(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetAlert returns one alert.
func (s *Store) GetAlert(ctx context.Context, id string) (Alert, error) {
	return scanAlert(s.r.QueryRowContext(ctx, `SELECT `+alertCols+` FROM alert a JOIN device d ON d.id = a.device_id WHERE a.id = ?`, id))
}

// AlertEvents returns an alert's timeline, oldest first.
func (s *Store) AlertEvents(ctx context.Context, alertID string) ([]AlertEvent, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT COALESCE(from_state, ''), to_state, at, value
		FROM alert_event WHERE alert_id = ? ORDER BY at, id`, alertID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AlertEvent
	for rows.Next() {
		var e AlertEvent
		var at int64
		var v sql.NullFloat64
		if err := rows.Scan(&e.From, &e.To, &at, &v); err != nil {
			return nil, err
		}
		e.At = fromMS(at)
		if v.Valid {
			e.Value = &v.Float64
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// AcknowledgeAlert records who acknowledged an alert. It only changes
// metadata; acknowledging twice keeps the first acknowledgement.
func (s *Store) AcknowledgeAlert(ctx context.Context, id, by string, at time.Time) (Alert, error) {
	res, err := s.w.ExecContext(ctx, `UPDATE alert SET acknowledged_at = COALESCE(acknowledged_at, ?),
		acknowledged_by = COALESCE(acknowledged_by, ?) WHERE id = ?`, ms(at), by, id)
	if err != nil {
		return Alert{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Alert{}, ErrNotFound
	}
	return s.GetAlert(ctx, id)
}

// ActiveAlertCounts returns the number of firing or recovering alerts per device.
func (s *Store) ActiveAlertCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT device_id, COUNT(*) FROM alert
		WHERE state IN ('firing', 'recovering') GROUP BY device_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}
