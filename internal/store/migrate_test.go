package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/metrics"
	"github.com/Christopher-Doyle/PULSE/internal/testutil"
)

func openTemp(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(testutil.TempDir(t), "pulse.db"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// newTestStore returns a migrated store with a controllable clock.
func newTestStore(t *testing.T, now *time.Time) *Store {
	t.Helper()
	opts := Options{}
	if now != nil {
		opts.Now = func() time.Time { return *now }
	}
	s, err := Open(filepath.Join(testutil.TempDir(t), "pulse.db"), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err := s.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMigrateEmptyDatabase(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	if err := s.CheckSchema(ctx); !errors.Is(err, ErrMigrationsPending) {
		t.Fatalf("CheckSchema on empty db = %v, want ErrMigrationsPending", err)
	}
	res, err := s.Migrate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	all, _ := Migrations()
	if len(res.Applied) != len(all) {
		t.Fatalf("applied %d migrations, want %d", len(res.Applied), len(all))
	}
	if res.BackupPath != "" {
		t.Fatalf("empty database should not be backed up, got %s", res.BackupPath)
	}
	if err := s.CheckSchema(ctx); err != nil {
		t.Fatalf("CheckSchema after migrate: %v", err)
	}
	// Second run is a no-op.
	res, err = s.Migrate(ctx)
	if err != nil || len(res.Applied) != 0 {
		t.Fatalf("second migrate = %+v, %v; want no-op", res, err)
	}
}

func TestMigrateExistingDatabaseBacksUpFirst(t *testing.T) {
	ctx := context.Background()
	dir := testutil.TempDir(t)
	dbPath := filepath.Join(dir, "pulse.db")
	s, err := Open(dbPath, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// Apply only the first migration by hand to simulate an older database.
	all, _ := Migrations()
	if err := s.ensureMigrationTable(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.w.ExecContext(ctx, all[0].SQL); err != nil {
		t.Fatal(err)
	}
	if _, err := s.w.ExecContext(ctx, `INSERT INTO schema_migrations VALUES (1, ?, 0)`, all[0].Name); err != nil {
		t.Fatal(err)
	}
	res, err := s.Migrate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Applied) != len(all)-1 {
		t.Fatalf("applied %v, want %d migrations", res.Applied, len(all)-1)
	}
	if res.BackupPath == "" {
		t.Fatal("expected a backup of the existing database")
	}
	if _, err := os.Stat(res.BackupPath); err != nil {
		t.Fatalf("backup file missing: %v", err)
	}
}

func TestSchemaNewerThanBinaryIsRejected(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	if _, err := s.w.ExecContext(ctx, `INSERT INTO schema_migrations VALUES (999, 'future', 0)`); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckSchema(ctx); !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("CheckSchema = %v, want ErrSchemaTooNew", err)
	}
}

func TestSeededDefinitionsMatchCatalog(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	rows, err := s.r.QueryContext(ctx, `SELECT name, unit, type FROM metric_definition`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string][2]string{}
	for rows.Next() {
		var n, u, ty string
		if err := rows.Scan(&n, &u, &ty); err != nil {
			t.Fatal(err)
		}
		got[n] = [2]string{u, ty}
	}
	for _, d := range metrics.Builtin() {
		g, ok := got[d.Name]
		if !ok {
			t.Errorf("metric %s missing from migration seed", d.Name)
			continue
		}
		if g != [2]string{d.Unit, d.Type} {
			t.Errorf("metric %s = %v, catalog says %s/%s", d.Name, g, d.Unit, d.Type)
		}
	}
	if len(got) != len(metrics.Builtin()) {
		t.Errorf("seed has %d metrics, catalog has %d", len(got), len(metrics.Builtin()))
	}
}

func TestForeignKeysAndWALEnabled(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	var fk int
	if err := s.w.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, %v", fk, err)
	}
	var mode string
	if err := s.w.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q, %v", mode, err)
	}
}
