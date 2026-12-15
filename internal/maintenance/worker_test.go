package maintenance

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/settings"
	"github.com/Christopher-Doyle/PULSE/internal/store"
	"github.com/Christopher-Doyle/PULSE/internal/testutil"
)

type gate struct{ v atomic.Bool }

func (g *gate) SetQuotaExceeded(b bool) { g.v.Store(b) }
func (g *gate) QuotaExceeded() bool     { return g.v.Load() }

func setup(t *testing.T, quotaMB int) (*Worker, *gate, *[]error) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	st, err := store.Open(filepath.Join(testutil.TempDir(t), "m.db"), store.Options{Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	set := settings.New(st, settings.Values{RetentionRawHours: 24, RetentionMinuteDays: 7, RetentionHourDays: 30, DiskQuotaMB: quotaMB, DefaultSampleIntervalSec: 5})
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	g := &gate{}
	var rollups []error
	w := &Worker{Store: st, Settings: set, Quota: g, Now: clock,
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		OnRollup: func(_ time.Time, err error) { rollups = append(rollups, err) }}
	return w, g, &rollups
}

func TestRunOnceRecordsRollupAndLeavesGateOpen(t *testing.T) {
	w, g, rollups := setup(t, 64)
	if err := w.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(*rollups) != 1 || (*rollups)[0] != nil {
		t.Fatalf("rollups = %v", *rollups)
	}
	if g.QuotaExceeded() {
		t.Fatal("an empty database is under a 64 MB quota")
	}
	if w.lastPurge.IsZero() {
		t.Fatal("first pass should purge")
	}
}

func TestQuotaGateClosesAndReopensWithHysteresis(t *testing.T) {
	// A zero quota is always exceeded: the gate must close.
	w, g, _ := setup(t, 0)
	ctx := context.Background()
	if err := w.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if !g.QuotaExceeded() {
		t.Fatal("gate should close when used bytes reach the quota")
	}
	// Raising the quota far above use reopens it.
	q := 64
	if _, err := w.Settings.Update(ctx, settings.Patch{DiskQuotaMB: &q}); err != nil {
		t.Fatal(err)
	}
	if err := w.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if g.QuotaExceeded() {
		t.Fatal("gate should reopen below 95% of the quota")
	}
}
