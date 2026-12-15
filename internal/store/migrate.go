package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// ErrMigrationsPending means the schema is behind the binary; run
// `pulse-server migrate`.
var ErrMigrationsPending = errors.New("store: database migrations are pending; run `pulse-server migrate`")

// ErrSchemaTooNew means the database was migrated by a newer binary.
var ErrSchemaTooNew = errors.New("store: database schema is newer than this binary")

// Migration is one versioned SQL file.
type Migration struct {
	Version int
	Name    string
	SQL     string
}

// Migrations returns the embedded migrations in version order.
func Migrations() ([]Migration, error) {
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return nil, err
	}
	var out []Migration
	seen := map[int]bool{}
	for _, e := range entries {
		name := e.Name()
		prefix, _, ok := strings.Cut(name, "_")
		if !ok || !strings.HasSuffix(name, ".sql") {
			return nil, fmt.Errorf("store: bad migration file name %q", name)
		}
		v, err := strconv.Atoi(prefix)
		if err != nil || v <= 0 {
			return nil, fmt.Errorf("store: bad migration version in %q", name)
		}
		if seen[v] {
			return nil, fmt.Errorf("store: duplicate migration version %d", v)
		}
		seen[v] = true
		body, err := fs.ReadFile(migrationFS, path.Join("migrations", name))
		if err != nil {
			return nil, err
		}
		out = append(out, Migration{Version: v, Name: strings.TrimSuffix(name, ".sql"), SQL: string(body)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	for i, m := range out {
		if m.Version != i+1 {
			return nil, fmt.Errorf("store: migration versions must be contiguous; missing %d", i+1)
		}
	}
	return out, nil
}

func (s *Store) ensureMigrationTable(ctx context.Context) error {
	_, err := s.w.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    INTEGER PRIMARY KEY,
		name       TEXT    NOT NULL,
		applied_at INTEGER NOT NULL
	)`)
	return err
}

// SchemaVersion returns the highest applied migration (0 for an empty DB).
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var exists int
	err := s.r.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'`).Scan(&exists)
	if err != nil || exists == 0 {
		return 0, err
	}
	var v sql.NullInt64
	if err := s.r.QueryRowContext(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&v); err != nil {
		return 0, err
	}
	return int(v.Int64), nil
}

// Pending returns migrations not yet applied.
func (s *Store) Pending(ctx context.Context) ([]Migration, error) {
	all, err := Migrations()
	if err != nil {
		return nil, err
	}
	cur, err := s.SchemaVersion(ctx)
	if err != nil {
		return nil, err
	}
	if cur > len(all) {
		return nil, ErrSchemaTooNew
	}
	return all[cur:], nil
}

// CheckSchema returns ErrMigrationsPending if the database is behind.
func (s *Store) CheckSchema(ctx context.Context) error {
	p, err := s.Pending(ctx)
	if err != nil {
		return err
	}
	if len(p) > 0 {
		return ErrMigrationsPending
	}
	return nil
}

// MigrateResult reports what Migrate did.
type MigrateResult struct {
	Applied    []string
	BackupPath string
}

// Migrate applies pending migrations, each in its own transaction. When the
// database already holds an applied schema it is first copied to a
// timestamped backup file next to it (VACUUM INTO). Migrations only ever
// add; nothing is dropped automatically.
func (s *Store) Migrate(ctx context.Context) (MigrateResult, error) {
	var res MigrateResult
	pending, err := s.Pending(ctx)
	if err != nil {
		return res, err
	}
	if len(pending) == 0 {
		return res, nil
	}
	cur, err := s.SchemaVersion(ctx)
	if err != nil {
		return res, err
	}
	if cur > 0 {
		backup := fmt.Sprintf("%s.bak-v%d-%s", s.path, cur, s.now().UTC().Format("20060102T150405Z"))
		if _, err := os.Stat(backup); err == nil {
			return res, fmt.Errorf("store: backup %s already exists", backup)
		}
		if _, err := s.w.ExecContext(ctx, `VACUUM INTO ?`, backup); err != nil {
			return res, fmt.Errorf("store: backup before migrate: %w", err)
		}
		res.BackupPath = backup
	}
	if err := s.ensureMigrationTable(ctx); err != nil {
		return res, err
	}
	for _, m := range pending {
		err := s.withTx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, m.SQL); err != nil {
				return fmt.Errorf("apply %s: %w", m.Name, err)
			}
			_, err := tx.ExecContext(ctx,
				`INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)`,
				m.Version, m.Name, ms(s.now()))
			return err
		})
		if err != nil {
			return res, fmt.Errorf("store: %w", err)
		}
		res.Applied = append(res.Applied, m.Name)
	}
	return res, nil
}
