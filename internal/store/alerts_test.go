package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/ids"
)

func cpuRuleRow(id string) AlertRule {
	return AlertRule{ID: id, Name: "Hot CPU", Metric: "cpu.utilisation", Op: ">", Threshold: 90, DurationSec: 60,
		ClearThreshold: 75, ClearDurationSec: 30, CooldownSec: 300, Enabled: true}
}

func TestAlertRuleVersioning(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	id := ids.NewUUID()

	r, err := s.PutAlertRule(ctx, cpuRuleRow(id), 0, now)
	if err != nil || r.Version != 1 {
		t.Fatalf("create: %+v %v", r, err)
	}
	if _, err := s.PutAlertRule(ctx, cpuRuleRow(id), 0, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("second create = %v, want conflict", err)
	}
	upd := cpuRuleRow(id)
	upd.Threshold = 95
	r, err = s.PutAlertRule(ctx, upd, 1, now.Add(time.Minute))
	if err != nil || r.Version != 2 || r.Threshold != 95 {
		t.Fatalf("update: %+v %v", r, err)
	}
	if _, err := s.PutAlertRule(ctx, upd, 1, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale update = %v, want conflict", err)
	}
	if _, err := s.PutAlertRule(ctx, cpuRuleRow(ids.NewUUID()), 3, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update of missing rule = %v, want not found", err)
	}
	bad := cpuRuleRow(ids.NewUUID())
	missing := ids.NewUUID()
	bad.DeviceID = &missing
	if _, err := s.PutAlertRule(ctx, bad, 0, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rule for unknown device = %v, want not found", err)
	}
}

func TestAlertLifecycleStorage(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	dev := mustDevice(t, s, "box")
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	rule, err := s.PutAlertRule(ctx, cpuRuleRow(ids.NewUUID()), 0, now)
	if err != nil {
		t.Fatal(err)
	}
	alertID := ids.NewUUID()
	fired := now.Add(time.Minute)
	peak, last := 97.0, 95.0
	a := Alert{ID: alertID, RuleID: rule.ID, DeviceID: dev.ID, State: "firing", StartedAt: now, FiredAt: &fired,
		LastObservedAt: fired, LastValue: &last, PeakValue: &peak, RuleSnapshot: `{"threshold":90}`}
	st := RuleState{RuleID: rule.ID, DeviceID: dev.ID, Phase: "firing", PhaseSince: &fired, StartedAt: &now,
		LastObservedAt: &fired, AlertID: &alertID, Peak: &peak, Last: &last}
	err = s.ApplyAlertChanges(ctx, []AlertChange{{State: st, Alert: &a, Insert: true, Events: []AlertEvent{
		{To: "pending", At: now}, {From: "pending", To: "firing", At: fired, Value: &last},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	counts, _ := s.ActiveAlertCounts(ctx)
	if counts[dev.ID] != 1 {
		t.Fatalf("active counts = %v", counts)
	}

	got, err := s.AcknowledgeAlert(ctx, alertID, "owner", fired.Add(time.Second))
	if err != nil || got.AcknowledgedBy == nil || *got.AcknowledgedBy != "owner" || got.DeviceLabel != "box" {
		t.Fatalf("ack: %+v %v", got, err)
	}
	again, _ := s.AcknowledgeAlert(ctx, alertID, "someone-else", fired.Add(time.Hour))
	if *again.AcknowledgedBy != "owner" || !again.AcknowledgedAt.Equal(*got.AcknowledgedAt) {
		t.Fatalf("second ack overwrote the first: %+v", again)
	}
	if _, err := s.AcknowledgeAlert(ctx, ids.NewUUID(), "owner", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ack unknown = %v", err)
	}

	// Resolve it.
	ended := fired.Add(2 * time.Minute)
	a.State, a.EndedAt, a.LastObservedAt = "resolved", &ended, ended
	cool := ended.Add(5 * time.Minute)
	st = RuleState{RuleID: rule.ID, DeviceID: dev.ID, Phase: "ok", LastObservedAt: &ended, CooldownUntil: &cool}
	if err := s.ApplyAlertChanges(ctx, []AlertChange{{State: st, Alert: &a, Events: []AlertEvent{
		{From: "firing", To: "recovering", At: ended.Add(-30 * time.Second), Value: &last},
		{From: "recovering", To: "resolved", At: ended, Value: &last},
	}}}); err != nil {
		t.Fatal(err)
	}
	evs, _ := s.AlertEvents(ctx, alertID)
	if len(evs) != 4 || evs[0].From != "" || evs[0].Value != nil || evs[3].To != "resolved" || *evs[3].Value != 95 {
		t.Fatalf("events = %+v", evs)
	}
	open, _ := s.ListAlerts(ctx, AlertFilter{States: []string{"firing", "recovering"}})
	all, _ := s.ListAlerts(ctx, AlertFilter{DeviceID: dev.ID})
	if len(open) != 0 || len(all) != 1 || all[0].State != "resolved" {
		t.Fatalf("open %d all %+v", len(open), all)
	}
	states, _ := s.LoadRuleStates(ctx)
	if len(states) != 1 || states[0].Phase != "ok" || states[0].AlertID != nil || !states[0].CooldownUntil.Equal(cool) {
		t.Fatalf("states = %+v", states)
	}

	// Deleting the device removes its alerts and state.
	if err := s.DeleteDevice(ctx, dev.ID); err != nil {
		t.Fatal(err)
	}
	if all, _ := s.ListAlerts(ctx, AlertFilter{}); len(all) != 0 {
		t.Fatalf("alerts survived device deletion: %d", len(all))
	}
}
