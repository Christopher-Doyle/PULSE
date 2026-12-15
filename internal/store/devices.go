package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Device is a registered (or synthetic) monitored machine.
type Device struct {
	ID                string
	Label             string
	TokenHash         string
	Platform          string
	CreatedAt         time.Time
	UpdatedAt         time.Time
	LastSeen          *time.Time
	Status            string
	SampleIntervalSec int
	Synthetic         bool
}

// AgentStatus is the latest self-report from a device's agent.
type AgentStatus struct {
	DeviceID       string
	BufferDepth    int
	DroppedSamples int64
	SendErrors     int64
	AgentVersion   string
	ReportedState  string
	StartedAt      *time.Time
	UpdatedAt      time.Time
}

const deviceCols = `id, label, token_hash, platform, created_at, updated_at, last_seen, status, sample_interval_sec, synthetic`

func scanDevice(row interface{ Scan(...any) error }) (Device, error) {
	var d Device
	var created, updated int64
	var last sql.NullInt64
	var synthetic int
	err := row.Scan(&d.ID, &d.Label, &d.TokenHash, &d.Platform, &created, &updated, &last, &d.Status, &d.SampleIntervalSec, &synthetic)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	d.CreatedAt, d.UpdatedAt, d.LastSeen, d.Synthetic = fromMS(created), fromMS(updated), nullMS(last), synthetic == 1
	return d, err
}

// CreateDevice inserts a device.
func (s *Store) CreateDevice(ctx context.Context, d Device) error {
	now := ms(s.now())
	created := now
	if !d.CreatedAt.IsZero() { // the synthetic demo backdates its fleet
		created = ms(d.CreatedAt)
	}
	if d.SampleIntervalSec == 0 {
		d.SampleIntervalSec = 5
	}
	if d.Status == "" {
		d.Status = "starting"
	}
	_, err := s.w.ExecContext(ctx, `INSERT INTO device (`+deviceCols+`) VALUES (?, ?, ?, ?, ?, ?, NULL, ?, ?, ?)`,
		d.ID, d.Label, d.TokenHash, d.Platform, created, now, d.Status, d.SampleIntervalSec, boolInt(d.Synthetic))
	return err
}

// GetDevice returns one device.
func (s *Store) GetDevice(ctx context.Context, id string) (Device, error) {
	return scanDevice(s.r.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM device WHERE id = ?`, id))
}

// DeviceByTokenHash finds the device owning an agent token hash.
func (s *Store) DeviceByTokenHash(ctx context.Context, hash string) (Device, error) {
	return scanDevice(s.r.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM device WHERE token_hash = ?`, hash))
}

// ListDevices returns all devices ordered by label then ID.
func (s *Store) ListDevices(ctx context.Context) ([]Device, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT `+deviceCols+` FROM device ORDER BY label COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeviceUpdate holds optional field changes.
type DeviceUpdate struct {
	Label             *string
	SampleIntervalSec *int
}

// UpdateDevice applies a partial update.
func (s *Store) UpdateDevice(ctx context.Context, id string, u DeviceUpdate) (Device, error) {
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE device SET
			label = coalesce(?, label),
			sample_interval_sec = coalesce(?, sample_interval_sec),
			updated_at = ?
			WHERE id = ?`, u.Label, u.SampleIntervalSec, ms(s.now()), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return Device{}, err
	}
	return s.GetDevice(ctx, id)
}

// DeleteDevice removes a device; samples, rollups, targets, checks, rules
// scoped to it and alerts cascade.
func (s *Store) DeleteDevice(ctx context.Context, id string) error {
	res, err := s.w.ExecContext(ctx, `DELETE FROM device WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetDeviceStatus records a status change.
func (s *Store) SetDeviceStatus(ctx context.Context, id, status string) error {
	_, err := s.w.ExecContext(ctx, `UPDATE device SET status = ? WHERE id = ?`, status, id)
	return err
}

// GetAgentStatus returns the last agent self-report, or ErrNotFound.
func (s *Store) GetAgentStatus(ctx context.Context, deviceID string) (AgentStatus, error) {
	var a AgentStatus
	var started sql.NullInt64
	var updated int64
	err := s.r.QueryRowContext(ctx, `SELECT device_id, buffer_depth, dropped_samples, send_errors, agent_version,
		reported_state, started_at, updated_at FROM agent_status WHERE device_id = ?`, deviceID).
		Scan(&a.DeviceID, &a.BufferDepth, &a.DroppedSamples, &a.SendErrors, &a.AgentVersion, &a.ReportedState, &started, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	a.StartedAt, a.UpdatedAt = nullMS(started), fromMS(updated)
	return a, err
}

// RegistrationToken is a single-use enrolment secret (hash stored only).
type RegistrationToken struct {
	ID        string
	TokenHash string
	CreatedAt time.Time
	ExpiresAt time.Time
	UsedAt    *time.Time
	DeviceID  *string // the device it enrolled or rotated, once used
	// ForDeviceID binds the token to one existing device: it can then only
	// rotate that device's agent token.
	ForDeviceID *string
}

// CreateRegistrationToken stores a new token hash.
func (s *Store) CreateRegistrationToken(ctx context.Context, t RegistrationToken) error {
	_, err := s.w.ExecContext(ctx, `INSERT INTO registration_token (id, token_hash, created_at, expires_at, for_device_id) VALUES (?, ?, ?, ?, ?)`,
		t.ID, t.TokenHash, ms(t.CreatedAt), ms(t.ExpiresAt), t.ForDeviceID)
	return err
}

// ListRegistrationTokens returns tokens, newest first, at most 100.
func (s *Store) ListRegistrationTokens(ctx context.Context) ([]RegistrationToken, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT id, created_at, expires_at, used_at, device_id, for_device_id
		FROM registration_token ORDER BY created_at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RegistrationToken
	for rows.Next() {
		var t RegistrationToken
		var c, e int64
		var used sql.NullInt64
		var dev, forDev sql.NullString
		if err := rows.Scan(&t.ID, &c, &e, &used, &dev, &forDev); err != nil {
			return nil, err
		}
		t.CreatedAt, t.ExpiresAt, t.UsedAt = fromMS(c), fromMS(e), nullMS(used)
		if dev.Valid {
			t.DeviceID = &dev.String
		}
		if forDev.Valid {
			t.ForDeviceID = &forDev.String
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ErrTokenInvalid covers unknown, expired and already-used registration
// tokens alike, so callers cannot probe which case applied.
var ErrTokenInvalid = errors.New("store: registration token invalid")

// ReplaceDeviceToken consumes a registration token bound to the device and
// rotates the device's agent token in one transaction (re-registration
// keeps history). A token bound to another device, or to none, is refused
// and left unused.
func (s *Store) ReplaceDeviceToken(ctx context.Context, regTokenHash, deviceID, newTokenHash string) error {
	now := s.now()
	return s.withTx(ctx, func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM device WHERE id = ? AND synthetic = 0`, deviceID).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			// Do not consume the token for a device that cannot be rotated.
			return ErrTokenInvalid
		}
		res, err := tx.ExecContext(ctx, `UPDATE registration_token SET used_at = ?, device_id = ?
			WHERE token_hash = ? AND used_at IS NULL AND expires_at > ? AND for_device_id = ?`,
			ms(now), deviceID, regTokenHash, ms(now), deviceID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrTokenInvalid
		}
		_, err = tx.ExecContext(ctx, `UPDATE device SET token_hash = ?, updated_at = ? WHERE id = ?`, newTokenHash, ms(now), deviceID)
		return err
	})
}

// RegisterDevice atomically consumes a registration token and creates the
// device. The token is marked used in the same transaction, so it can never
// enrol two devices. A token bound to an existing device cannot enrol one.
func (s *Store) RegisterDevice(ctx context.Context, tokenHash string, d Device) error {
	now := s.now()
	return s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE registration_token SET used_at = ?
			WHERE token_hash = ? AND used_at IS NULL AND expires_at > ? AND for_device_id IS NULL`, ms(now), tokenHash, ms(now))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrTokenInvalid
		}
		if d.SampleIntervalSec == 0 {
			d.SampleIntervalSec = 5
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO device (`+deviceCols+`) VALUES (?, ?, ?, ?, ?, ?, NULL, 'starting', ?, 0)`,
			d.ID, d.Label, d.TokenHash, d.Platform, ms(now), ms(now), d.SampleIntervalSec); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE registration_token SET device_id = ? WHERE token_hash = ?`, d.ID, tokenHash)
		return err
	})
}
