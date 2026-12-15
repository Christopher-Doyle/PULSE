package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
)

// Setting keys stored in the setting table. Values override the
// environment defaults once the owner changes them in the dashboard.
const (
	SettingRetentionRawHours   = "retention_raw_hours"
	SettingRetentionMinuteDays = "retention_minute_days"
	SettingRetentionHourDays   = "retention_hour_days"
	SettingDiskQuotaMB         = "disk_quota_mb"
	SettingDefaultInterval     = "default_sample_interval_sec"
)

// IntSettings returns all integer settings that have been stored.
func (s *Store) IntSettings(ctx context.Context) (map[string]int, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT key, value FROM setting`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		if n, err := strconv.Atoi(v); err == nil {
			out[k] = n
		}
	}
	return out, rows.Err()
}

// PutIntSettings upserts settings atomically.
func (s *Store) PutIntSettings(ctx context.Context, vals map[string]int) error {
	now := ms(s.now())
	return s.withTx(ctx, func(tx *sql.Tx) error {
		for k, v := range vals {
			if _, err := tx.ExecContext(ctx, `INSERT INTO setting (key, value, updated_at) VALUES (?, ?, ?)
				ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
				k, strconv.Itoa(v), now); err != nil {
				return err
			}
		}
		return nil
	})
}

// AuditEvent records a security-relevant mutation. Details must never hold
// secrets.
type AuditEvent struct {
	Actor         string
	Action        string
	ResourceID    string
	CorrelationID string
	Detail        map[string]any
}

// Audit appends an audit record.
func (s *Store) Audit(ctx context.Context, e AuditEvent) error {
	detail := "{}"
	if len(e.Detail) > 0 {
		b, err := json.Marshal(e.Detail)
		if err != nil {
			return err
		}
		detail = string(b)
	}
	_, err := s.w.ExecContext(ctx, `INSERT INTO audit_event (at, actor, action, resource_id, correlation_id, detail_json)
		VALUES (?, ?, ?, ?, ?, ?)`, ms(s.now()), e.Actor, e.Action, e.ResourceID, e.CorrelationID, detail)
	return err
}
