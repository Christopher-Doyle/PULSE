package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Owner is the single dashboard account.
type Owner struct {
	Username     string
	PasswordHash string
}

// ErrOwnerExists is returned when setup runs a second time.
var ErrOwnerExists = errors.New("store: owner already exists")

// GetOwner returns the owner account or ErrNotFound before first-run setup.
func (s *Store) GetOwner(ctx context.Context) (Owner, error) {
	var o Owner
	err := s.r.QueryRowContext(ctx, `SELECT username, password_hash FROM owner WHERE id = 1`).Scan(&o.Username, &o.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return o, ErrNotFound
	}
	return o, err
}

// CreateOwner inserts the owner exactly once.
func (s *Store) CreateOwner(ctx context.Context, o Owner) error {
	now := ms(s.now())
	r, err := s.w.ExecContext(ctx, `INSERT INTO owner (id, username, password_hash, created_at, updated_at)
		VALUES (1, ?, ?, ?, ?) ON CONFLICT (id) DO NOTHING`, o.Username, o.PasswordHash, now, now)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return ErrOwnerExists
	}
	return nil
}

// ResetOwner deletes the owner account and every owner session, so the
// next visit to the dashboard offers first-run setup again. Devices, data
// and settings are kept. It reports whether there was an owner.
func (s *Store) ResetOwner(ctx context.Context) (bool, error) {
	var had bool
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM session WHERE kind = 'owner'`); err != nil {
			return err
		}
		r, err := tx.ExecContext(ctx, `DELETE FROM owner`)
		if err != nil {
			return err
		}
		n, _ := r.RowsAffected()
		had = n > 0
		return nil
	})
	return had, err
}

// Session is a dashboard session (ID stored hashed).
type Session struct {
	IDHash    string
	Kind      string
	CSRFToken string
	CreatedAt time.Time
	ExpiresAt time.Time
	LastSeen  time.Time
}

// CreateSession stores a new session.
func (s *Store) CreateSession(ctx context.Context, se Session) error {
	_, err := s.w.ExecContext(ctx, `INSERT INTO session (id_hash, kind, csrf_token, created_at, expires_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?)`, se.IDHash, se.Kind, se.CSRFToken, ms(se.CreatedAt), ms(se.ExpiresAt), ms(se.LastSeen))
	return err
}

// GetSession returns an unexpired session.
func (s *Store) GetSession(ctx context.Context, idHash string, now time.Time) (Session, error) {
	var se Session
	var c, e, l int64
	err := s.r.QueryRowContext(ctx, `SELECT id_hash, kind, csrf_token, created_at, expires_at, last_seen_at
		FROM session WHERE id_hash = ? AND expires_at > ?`, idHash, ms(now)).Scan(&se.IDHash, &se.Kind, &se.CSRFToken, &c, &e, &l)
	if errors.Is(err, sql.ErrNoRows) {
		return se, ErrNotFound
	}
	se.CreatedAt, se.ExpiresAt, se.LastSeen = fromMS(c), fromMS(e), fromMS(l)
	return se, err
}

// TouchSession slides a session's expiry.
func (s *Store) TouchSession(ctx context.Context, idHash string, now, expires time.Time) error {
	_, err := s.w.ExecContext(ctx, `UPDATE session SET last_seen_at = ?, expires_at = ? WHERE id_hash = ?`, ms(now), ms(expires), idHash)
	return err
}

// DeleteSession removes a session (logout).
func (s *Store) DeleteSession(ctx context.Context, idHash string) error {
	_, err := s.w.ExecContext(ctx, `DELETE FROM session WHERE id_hash = ?`, idHash)
	return err
}

// DeleteSessionsOfKind removes all sessions of a kind (e.g. on password change).
func (s *Store) DeleteSessionsOfKind(ctx context.Context, kind string) error {
	_, err := s.w.ExecContext(ctx, `DELETE FROM session WHERE kind = ?`, kind)
	return err
}
