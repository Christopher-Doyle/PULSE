package alerts

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/httpx"
	"github.com/Christopher-Doyle/PULSE/internal/ids"
	"github.com/Christopher-Doyle/PULSE/internal/store"
	"github.com/Christopher-Doyle/PULSE/internal/testutil"
)

type fakePub struct {
	mu     sync.Mutex
	states []string
}

func (p *fakePub) Publish(typ, _ string, payload any) api.Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	if v, ok := payload.(api.AlertView); ok && typ == api.EventAlert {
		p.states = append(p.states, v.State)
	}
	return api.Event{}
}

type harness struct {
	st  *store.Store
	svc *Service
	pub *fakePub
	dev store.Device
	now time.Time
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	h := &harness{pub: &fakePub{}, now: t0}
	st, err := store.Open(filepath.Join(testutil.TempDir(t), "pulse.db"), store.Options{Now: func() time.Time { return h.now }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	h.st = st
	h.dev = store.Device{ID: ids.NewUUID(), Label: "build-box", TokenHash: ids.HashToken("x")}
	if err := st.CreateDevice(ctx, h.dev); err != nil {
		t.Fatal(err)
	}
	h.restart(t)
	return h
}

func (h *harness) restart(t *testing.T) {
	t.Helper()
	svc, err := New(context.Background(), h.st, h.pub, slog.New(slog.NewTextHandler(io.Discard, nil)), func() time.Time { return h.now })
	if err != nil {
		t.Fatal(err)
	}
	h.svc = svc
}

func (h *harness) cpuRule(t *testing.T) api.AlertRuleView {
	t.Helper()
	v, created, err := h.svc.PutRule(context.Background(), ids.NewUUID(), api.AlertRuleInput{
		Name: "Hot CPU", Metric: "cpu.utilisation", Op: ">", Threshold: 90, DurationSec: ip(60),
		ClearThreshold: 75, ClearDurationSec: ip(30), CooldownSec: ip(300),
	})
	if err != nil || !created {
		t.Fatalf("put rule: %v", err)
	}
	return v
}

// feed sends one batch of CPU samples every 5 s starting at offset sec.
func (h *harness) feed(sec int, values ...float64) {
	var rows []store.SampleRow
	for i, v := range values {
		at := t0.Add(time.Duration(sec+5*i) * time.Second)
		rows = append(rows, store.SampleRow{Metric: "cpu.utilisation", ObservedAt: at, Value: v})
		h.now = at
	}
	h.svc.BatchStored(context.Background(), h.dev, store.BatchResult{NewSamples: rows}, "healthy", "healthy")
}

func repeat(v float64, n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = v
	}
	return out
}

func TestSustainedSpikeFiresOnceAndClearsThroughHysteresis(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	rule := h.cpuRule(t)
	if rule.Sentence != "cpu.utilisation > 90 % for 1 m, clears < 75 % for 30 s, cooldown 5 m" {
		t.Fatalf("sentence %q", rule.Sentence)
	}

	h.feed(0, repeat(40, 6)...)    // quiet
	h.feed(30, repeat(96, 18)...)  // 90 s above 90: fires once, at 30+60 s
	h.feed(120, repeat(80, 12)...) // in the hysteresis band: still firing
	open, _ := h.svc.Active(ctx)
	if len(open) != 1 || open[0].State != "firing" {
		t.Fatalf("open alerts = %+v", open)
	}
	h.feed(180, repeat(60, 12)...) // clear for 60 s: resolves after 30 s
	all, _ := h.svc.List(ctx, store.AlertFilter{})
	if len(all) != 1 || all[0].State != "resolved" || *all[0].PeakValue != 96 || all[0].EndedAt == nil {
		t.Fatalf("alerts = %+v", all)
	}
	if got := all[0].FiredAt.Sub(t0); got != 90*time.Second {
		t.Fatalf("fired at +%v, want +90s", got)
	}
	d, err := h.svc.Get(ctx, all[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var steps []string
	for _, e := range d.Events {
		steps = append(steps, e.To)
	}
	if want := []string{"pending", "firing", "recovering", "resolved"}; !equal(steps, want) {
		t.Fatalf("timeline %v, want %v", steps, want)
	}
	if d.Events[0].Value == nil || *d.Events[0].Value != 96 {
		t.Fatalf("pending event value = %v", d.Events[0].Value)
	}
	// The live stream gets each alert's state once per batch; recovering and
	// resolved fell in the same batch here, and the stored timeline has both.
	if !equal(h.pub.states, []string{"firing", "resolved"}) {
		t.Fatalf("published %v", h.pub.states)
	}

	// A new spike inside the cooldown stays pending and opens no alert.
	h.feed(300, repeat(97, 24)...)
	if all, _ := h.svc.List(ctx, store.AlertFilter{}); len(all) != 1 {
		t.Fatalf("alert fired during cooldown: %d alerts", len(all))
	}
}

func TestPendingBreachSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.cpuRule(t)
	h.feed(0, repeat(95, 8)...) // 35 s of breach
	h.restart(t)
	h.feed(40, repeat(95, 6)...) // crosses 60 s after the restart
	open, _ := h.svc.Active(ctx)
	if len(open) != 1 || open[0].StartedAt != t0 {
		t.Fatalf("open = %+v", open)
	}
	d, _ := h.svc.Get(ctx, open[0].ID)
	if d.Events[0].Value != nil {
		t.Fatalf("pending value after restart should be unknown, got %v", *d.Events[0].Value)
	}
}

func TestReplayedBatchDoesNotMoveTheMachine(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.cpuRule(t)
	h.feed(0, repeat(95, 14)...)
	h.feed(0, repeat(95, 14)...)
	all, _ := h.svc.List(ctx, store.AlertFilter{})
	if len(all) != 1 {
		t.Fatalf("%d alerts after replay", len(all))
	}
}

func TestRulesForOtherDevicesAndDisabledRulesAreIgnored(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	other := ids.NewUUID()
	off := false
	if _, _, err := h.svc.PutRule(ctx, ids.NewUUID(), api.AlertRuleInput{Name: "x", DeviceID: &other, Metric: "cpu.utilisation",
		Op: ">", Threshold: 10, ClearThreshold: 5}); err == nil {
		t.Fatal("rule for an unknown device accepted")
	}
	if _, _, err := h.svc.PutRule(ctx, ids.NewUUID(), api.AlertRuleInput{Name: "off", Metric: "cpu.utilisation",
		Op: ">", Threshold: 10, ClearThreshold: 5, Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	h.feed(0, repeat(95, 20)...)
	if all, _ := h.svc.List(ctx, store.AlertFilter{}); len(all) != 0 {
		t.Fatalf("disabled rule fired: %+v", all)
	}
}

func TestPutRuleValidationAndConflicts(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	_, _, err := h.svc.PutRule(ctx, ids.NewUUID(), api.AlertRuleInput{Name: "", Metric: "nope", Op: "=", DurationSec: ip(-1)})
	var he *httpx.Error
	if !errors.As(err, &he) || he.Status != http.StatusBadRequest {
		t.Fatalf("err = %v", err)
	}
	fields := map[string]bool{}
	for _, f := range he.Fields {
		fields[f.Field] = true
	}
	for _, f := range []string{"name", "metric", "op", "duration_sec"} {
		if !fields[f] {
			t.Errorf("no error for %s: %+v", f, he.Fields)
		}
	}
	_, _, err = h.svc.PutRule(ctx, ids.NewUUID(), api.AlertRuleInput{Name: "pct", Metric: "cpu.utilisation", Op: ">", Threshold: 150, ClearThreshold: 140})
	if !errors.As(err, &he) || he.Fields[0].Field != "clear_threshold" {
		t.Fatalf("percent range not enforced: %v", err)
	}

	r := h.cpuRule(t)
	in := api.AlertRuleInput{Name: "Hotter", Metric: "cpu.utilisation", Op: ">", Threshold: 95, ClearThreshold: 80, Version: r.Version}
	v, created, err := h.svc.PutRule(ctx, r.ID, in)
	if err != nil || created || v.Version != 2 || v.Threshold != 95 {
		t.Fatalf("update: %+v %v %v", v, created, err)
	}
	if _, _, err := h.svc.PutRule(ctx, r.ID, in); !errors.As(err, &he) || he.Status != http.StatusConflict {
		t.Fatalf("stale version = %v, want 409", err)
	}
	if err := h.svc.DeleteRule(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.DeleteRule(ctx, r.ID); !errors.As(err, &he) || he.Status != http.StatusNotFound {
		t.Fatalf("second delete = %v", err)
	}
}

func TestAcknowledgeIsMetadataOnly(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.cpuRule(t)
	h.feed(0, repeat(95, 14)...)
	open, _ := h.svc.Active(ctx)
	v, err := h.svc.Acknowledge(ctx, open[0].ID, "owner")
	if err != nil || v.AcknowledgedBy == nil || *v.AcknowledgedBy != "owner" || v.State != "firing" {
		t.Fatalf("ack: %+v %v", v, err)
	}
	if _, err := h.svc.Acknowledge(ctx, ids.NewUUID(), "owner"); err == nil {
		t.Fatal("ack of unknown alert succeeded")
	}
}

func ip(v int) *int { return &v }

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
