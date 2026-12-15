package demo

import (
	"context"
	"errors"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/alerts"
	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/store"
)

func strp(s string) *string { return &s }

func ip(v int) *int { return &v }

// Rules are the demo's alert rules, with fixed IDs so reseeding replaces them.
var Rules = []struct {
	ID string
	In api.AlertRuleInput
}{
	{
		// The build runner's 20 minute spike cycle fires this, then sits
		// between the fire and clear levels before resolving.
		ID: "5e1f0000-0000-4000-8000-0000000000b1",
		In: api.AlertRuleInput{Name: "Build runner saturated", DeviceID: strp(Fleet[2].ID), Metric: "cpu.utilisation",
			Op: ">", Threshold: 90, DurationSec: ip(120), ClearThreshold: 75, ClearDurationSec: ip(30), CooldownSec: ip(300)},
	},
	{
		ID: "5e1f0000-0000-4000-8000-0000000000b2",
		In: api.AlertRuleInput{Name: "NAS volume nearly full", DeviceID: strp(Fleet[1].ID), Metric: "disk.utilisation",
			Op: ">", Threshold: 90, DurationSec: ip(600), ClearThreshold: 85, ClearDurationSec: ip(60), CooldownSec: ip(3600)},
	},
	{
		ID: "5e1f0000-0000-4000-8000-0000000000b3",
		In: api.AlertRuleInput{Name: "Memory pressure", Metric: "memory.utilisation",
			Op: ">", Threshold: 92, DurationSec: ip(300), ClearThreshold: 85, ClearDurationSec: ip(60), CooldownSec: ip(900)},
	},
}

// SeedAlerts installs the demo rules and replays the seeded raw window
// through the evaluator, so the alert centre starts with the history those
// synthetic samples produce. It must run after SeedFleet.
func SeedAlerts(ctx context.Context, st *store.Store, svc *alerts.Service, end time.Time, h History) (int, error) {
	for _, r := range Rules {
		if err := st.DeleteAlertRule(ctx, r.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return 0, err
		}
		if _, _, err := svc.PutRule(ctx, r.ID, r.In); err != nil {
			return 0, err
		}
	}
	metrics := map[string]bool{}
	for _, r := range Rules {
		metrics[r.In.Metric] = true
	}
	for _, d := range Fleet {
		dev, err := st.GetDevice(ctx, d.ID)
		if err != nil {
			return 0, err
		}
		// Ten minutes per batch, like an agent catching up.
		var batch []store.SampleRow
		flush := func() {
			if len(batch) > 0 {
				svc.BatchStored(ctx, dev, store.BatchResult{NewSamples: batch}, "", "")
				batch = nil
			}
		}
		for t := end.Add(-h.Raw).Truncate(time.Minute); !t.After(end); t = t.Add(Step) {
			if !d.Online(t) {
				continue
			}
			vals := d.Values(t)
			for m := range metrics {
				batch = append(batch, store.SampleRow{Metric: m, ObservedAt: t, Seq: SeqAt(t), Value: vals[m]})
			}
			if len(batch) >= 120*len(metrics) {
				flush()
			}
		}
		flush()
	}
	all, err := svc.List(ctx, store.AlertFilter{Limit: 500})
	return len(all), err
}
