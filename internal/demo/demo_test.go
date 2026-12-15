package demo

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/alerts"
	"github.com/Christopher-Doyle/PULSE/internal/ids"
	"github.com/Christopher-Doyle/PULSE/internal/ingest"
	"github.com/Christopher-Doyle/PULSE/internal/metrics"
	"github.com/Christopher-Doyle/PULSE/internal/settings"
	"github.com/Christopher-Doyle/PULSE/internal/store"
	"github.com/Christopher-Doyle/PULSE/internal/testutil"
)

var t0 = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

func TestValuesAreDeterministicAndInRange(t *testing.T) {
	for _, d := range Fleet {
		for i := range 2000 {
			at := t0.Add(time.Duration(i) * 37 * time.Second)
			a, b := d.Values(at), d.Values(at)
			for _, def := range metrics.Builtin() {
				v, ok := a[def.Name]
				if !ok || v != b[def.Name] {
					t.Fatalf("%s %s at %s: %v vs %v", d.Label, def.Name, at, v, b[def.Name])
				}
				if def.Min != nil && v < *def.Min || def.Max != nil && v > *def.Max {
					t.Fatalf("%s %s = %v out of range", d.Label, def.Name, v)
				}
			}
			if a[metrics.MemoryUsed] > a[metrics.MemoryTotal] || a[metrics.DiskUsed] > a[metrics.DiskTotal] {
				t.Fatalf("%s used exceeds total at %s", d.Label, at)
			}
		}
	}
}

func TestScenarioShapes(t *testing.T) {
	runner, laptop, nas := Fleet[2], Fleet[4], Fleet[1]
	cycleStart := t0.Truncate(20 * time.Minute)
	if v := runner.Values(cycleStart.Add(time.Minute))[metrics.CPUUtilisation]; v < 90 {
		t.Fatalf("runner spike cpu = %v", v)
	}
	if v := runner.Values(cycleStart.Add(5 * time.Minute))[metrics.CPUUtilisation]; v < 78 || v > 90 {
		t.Fatalf("runner hysteresis band cpu = %v", v)
	}
	if v := runner.Values(cycleStart.Add(10 * time.Minute))[metrics.CPUUtilisation]; v > 60 {
		t.Fatalf("runner baseline cpu = %v", v)
	}

	off := t0.Truncate(30 * time.Minute)
	if laptop.Online(off.Add(time.Minute)) || !laptop.Online(off.Add(7*time.Minute)) {
		t.Fatal("laptop offline window misplaced")
	}
	if got := laptop.StartedAt(off.Add(10 * time.Minute)); !got.Equal(off.Add(6 * time.Minute)) {
		t.Fatalf("laptop restarted at %s, want end of offline window", got)
	}

	a := nas.Values(t0)[metrics.DiskUtilisation]
	b := nas.Values(t0.Add(24 * time.Hour))[metrics.DiskUtilisation]
	if b <= a && b > 75 { // allow the prune saw-tooth
		t.Fatalf("nas disk should fill: %v then %v", a, b)
	}

	flaky := Targets[0]
	hour := t0.Truncate(time.Hour)
	if flaky.Check(hour.Add(41 * time.Minute)).Success {
		t.Fatal("flaky check should fail inside its outage")
	}
	ok := 0
	for i := range 100 {
		if flaky.Check(hour.Add(time.Duration(i) * CheckEvery)).Success {
			ok++
		}
	}
	if ok < 80 || ok == 100 {
		t.Fatalf("flaky check success count outside the outage = %d/100", ok)
	}
}

func openStore(t *testing.T, now *time.Time) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(testutil.TempDir(t), "demo.db"), store.Options{Now: func() time.Time { return *now }, Disposable: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return st
}

var small = History{Raw: 10 * time.Minute, Minutes: 3 * time.Hour, Hours: 48 * time.Hour, Checks: time.Hour}

func TestSeedFleetIsRepeatableAndLeavesRealDevicesAlone(t *testing.T) {
	ctx := context.Background()
	now := t0
	st := openStore(t, &now)
	real := store.Device{ID: ids.NewUUID(), Label: "my-pc", TokenHash: ids.HashToken(ids.NewToken(ids.AgentTokenPrefix))}
	if err := st.CreateDevice(ctx, real); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		stats, err := SeedFleet(ctx, st, now, small)
		if err != nil {
			t.Fatal(err)
		}
		if stats.Devices != 6 || stats.RawSamples == 0 || stats.MinuteBuckets == 0 || stats.HourBuckets == 0 || stats.Checks == 0 {
			t.Fatalf("stats = %+v", stats)
		}
	}
	devs, err := st.ListDevices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 7 {
		t.Fatalf("devices = %d, want 6 synthetic + 1 real", len(devs))
	}
	for _, d := range devs {
		if d.ID == real.ID && d.Synthetic {
			t.Fatal("real device marked synthetic")
		}
		if d.ID != real.ID && (!d.Synthetic || d.LastSeen == nil) {
			t.Fatalf("synthetic device %+v", d)
		}
		// Synthetic devices are registered when their history begins.
		if want := now.Add(-small.Hours).Truncate(time.Hour); d.ID != real.ID && !d.CreatedAt.Equal(want) {
			t.Fatalf("%s created %v, want %v", d.Label, d.CreatedAt, want)
		}
	}
	// Hour buckets cover the requested span.
	pts, err := st.QueryRollup(ctx, Fleet[0].ID, metrics.CPUUtilisation, store.BucketHour, now.Add(-48*time.Hour), now, 100)
	if err != nil || len(pts) < 47 {
		t.Fatalf("hour buckets = %d, %v", len(pts), err)
	}
}

func TestSourceContinuesFromSeedThroughIngest(t *testing.T) {
	ctx := context.Background()
	now := t0
	st := openStore(t, &now)
	if _, err := SeedFleet(ctx, st, now, small); err != nil {
		t.Fatal(err)
	}
	clock := func() time.Time { return now }
	set := settings.New(st, settings.Values{RetentionRawHours: 24, RetentionMinuteDays: 7, RetentionHourDays: 30, DiskQuotaMB: 1024, DefaultSampleIntervalSec: 5})
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	ing := ingest.NewService(st, set, clock)
	if err := ing.LoadDefinitions(ctx); err != nil {
		t.Fatal(err)
	}
	src := &Source{Ingest: ing, Store: st, Now: clock, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := src.Start(ctx, now); err != nil {
		t.Fatal(err)
	}
	if n, err := src.Step(ctx); err != nil || n != 0 {
		t.Fatalf("nothing is due yet: %d, %v", n, err)
	}
	now = now.Add(30 * time.Second)
	n, err := src.Step(ctx)
	if err != nil {
		t.Fatal(err)
	}
	online := 0
	for _, d := range Fleet {
		for i := 1; i <= 6; i++ {
			if d.Online(t0.Add(time.Duration(i) * Step)) {
				online++
			}
		}
	}
	checks := 0
	for _, tg := range Targets { // one check each at t0+30s
		for _, d := range Fleet {
			if d.ID == tg.DeviceID && d.Online(t0.Add(CheckEvery)) {
				checks++
			}
		}
	}
	if want := online*len(metrics.Builtin()) + checks; n != want {
		t.Fatalf("accepted %d samples, want %d", n, want)
	}
	// A long pause is capped rather than replayed in full.
	now = now.Add(time.Hour)
	if n, err = src.Step(ctx); err != nil || n == 0 || n > 6*int(maxCatchUp/Step)*len(metrics.Builtin()) {
		t.Fatalf("catch-up accepted %d, %v", n, err)
	}
	latest, err := st.LatestValues(ctx, Fleet[0].ID, []string{metrics.CPUUtilisation})
	if err != nil {
		t.Fatal(err)
	}
	if latest[metrics.CPUUtilisation].ObservedAt.IsZero() {
		t.Fatalf("latest = %+v", latest)
	}
}

// BenchmarkSeedDefault measures a full demo seed (the startup cost of
// `pulse-server demo`).
func TestSeedAlertsReplaysTheSpikeCycle(t *testing.T) {
	ctx := context.Background()
	now := t0
	st := openStore(t, &now)
	h := small
	h.Raw = 2 * time.Hour
	for range 2 { // reseeding replaces the rules rather than conflicting
		if _, err := SeedFleet(ctx, st, now, h); err != nil {
			t.Fatal(err)
		}
		svc, err := alerts.New(ctx, st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), func() time.Time { return now })
		if err != nil {
			t.Fatal(err)
		}
		n, err := SeedAlerts(ctx, st, svc, now, h)
		if err != nil {
			t.Fatal(err)
		}
		// One alert per 20 minute spike: six in two hours, give or take
		// the cycles cut by the window edges.
		if n < 5 || n > 7 {
			t.Fatalf("%d alerts from two hours of spikes", n)
		}
		list, _ := svc.List(ctx, store.AlertFilter{Limit: 500})
		for _, a := range list {
			if a.DeviceLabel != "demo-build-runner" || !a.Synthetic {
				t.Fatalf("unexpected alert %+v", a)
			}
			if a.State != "resolved" && a.State != "firing" && a.State != "recovering" {
				t.Fatalf("state %s", a.State)
			}
		}
		resolved := list[len(list)-1]
		d, _ := svc.Get(ctx, resolved.ID)
		var steps []string
		for _, e := range d.Events {
			steps = append(steps, e.To)
		}
		// The 84% plateau sits between the fire (90) and clear (75) levels,
		// so the alert stays firing through it and resolves only afterwards.
		if len(steps) != 4 || steps[2] != "recovering" || d.Events[2].At.Sub(*d.FiredAt) < 4*time.Minute {
			t.Fatalf("timeline %v (fired %v, recovering %v)", steps, d.FiredAt, d.Events[2].At)
		}
	}
}

func BenchmarkSeedDefault(b *testing.B) {
	now := t0
	for b.Loop() {
		st, err := store.Open(filepath.Join(b.TempDir(), "bench.db"), store.Options{Now: func() time.Time { return now }, Disposable: true})
		if err != nil {
			b.Fatal(err)
		}
		if _, err := st.Migrate(context.Background()); err != nil {
			b.Fatal(err)
		}
		if _, err := SeedFleet(context.Background(), st, now, DefaultHistory); err != nil {
			b.Fatal(err)
		}
		st.Close()
	}
}
