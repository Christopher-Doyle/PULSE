// Package store persists PULSE data in SQLite (WAL mode): raw samples,
// rollups, retention, devices, alerts, health checks and sessions.
//
// Writes go through a single-connection pool so SQLite never sees competing
// writers; reads use a separate pool that WAL lets run concurrently.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver
)

// ErrNotFound is returned when a requested record does not exist.
var ErrNotFound = errors.New("store: not found")

// ErrConflict is returned on a version or uniqueness conflict.
var ErrConflict = errors.New("store: conflict")

// Store is the SQLite-backed persistence layer.
type Store struct {
	path string
	w    *sql.DB // single writer connection
	r    *sql.DB // concurrent readers
	now  func() time.Time
}

// Options tune Open.
type Options struct {
	// ReadOnlyConns sets the reader pool size (default 4).
	ReadOnlyConns int
	// Now overrides the clock (tests).
	Now func() time.Time
	// Disposable skips fsync (synchronous=OFF). Only for databases that are
	// rebuilt from scratch on start, such as the synthetic demo database:
	// a power loss may corrupt such a file.
	Disposable bool
}

func dsn(path string, readOnly, disposable bool) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "journal_mode(WAL)")
	if disposable {
		q.Add("_pragma", "synchronous(OFF)")
	} else {
		q.Add("_pragma", "synchronous(NORMAL)")
	}
	// 16 MiB page cache per connection (the default is 2 MiB).
	q.Add("_pragma", "cache_size(-16384)")
	if readOnly {
		q.Add("_pragma", "query_only(1)")
	}
	return "file:" + filepath.ToSlash(path) + "?" + q.Encode()
}

// Open opens (creating if needed) the database file at path. It does not
// apply migrations; call Migrate or CheckSchema explicitly.
func Open(path string, opts Options) (*Store, error) {
	if path == "" {
		return nil, errors.New("store: empty database path")
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("store: create data dir: %w", err)
		}
	}
	w, err := sql.Open("sqlite", dsn(path, false, opts.Disposable))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxIdleTime(0)
	if err := w.Ping(); err != nil {
		w.Close()
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	n := opts.ReadOnlyConns
	if n <= 0 {
		n = 4
	}
	r, err := sql.Open("sqlite", dsn(path, true, opts.Disposable))
	if err != nil {
		w.Close()
		return nil, err
	}
	r.SetMaxOpenConns(n)
	r.SetMaxIdleConns(n)
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Store{path: path, w: w, r: r, now: now}, nil
}

// BulkLoad runs fn with WAL auto-checkpointing suspended, then checkpoints
// once. Large loads (the demo seed) otherwise checkpoint every 1000 pages.
func (s *Store) BulkLoad(ctx context.Context, fn func() error) error {
	if _, err := s.w.ExecContext(ctx, `PRAGMA wal_autocheckpoint = 0`); err != nil {
		return err
	}
	ferr := fn()
	_, rerr := s.w.ExecContext(ctx, `PRAGMA wal_autocheckpoint = 1000`)
	_, cerr := s.w.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	return errors.Join(ferr, rerr, cerr)
}

// Close releases both connection pools.
func (s *Store) Close() error {
	return errors.Join(s.r.Close(), s.w.Close())
}

// Path returns the database file path.
func (s *Store) Path() string { return s.path }

// Ping checks that the database answers queries.
func (s *Store) Ping(ctx context.Context) error {
	var one int
	return s.r.QueryRowContext(ctx, "SELECT 1").Scan(&one)
}

// withTx runs fn in a write transaction on the single writer connection.
func (s *Store) withTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// ms converts a time to UTC epoch milliseconds.
func ms(t time.Time) int64 { return t.UTC().UnixMilli() }

// fromMS converts epoch milliseconds to a UTC time.
func fromMS(v int64) time.Time { return time.UnixMilli(v).UTC() }

// nullMS converts a nullable epoch-millisecond column to *time.Time.
func nullMS(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := fromMS(v.Int64)
	return &t
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
