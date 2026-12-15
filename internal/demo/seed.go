package demo

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/ids"
	"github.com/Christopher-Doyle/PULSE/internal/liveness"
	"github.com/Christopher-Doyle/PULSE/internal/metrics"
	"github.com/Christopher-Doyle/PULSE/internal/store"
)

// History controls how much synthetic history the seeder writes.
type History struct {
	Raw     time.Duration // raw 5 s samples
	Minutes time.Duration // 1-minute buckets
	Hours   time.Duration // 1-hour buckets
	Checks  time.Duration // health-check results
}

// DefaultHistory gives every dashboard range data while keeping startup
// quick: minute buckets cover the last 48 hours (ranges beyond that read
// the hourly tier) and hourly buckets cover 30 days.
var DefaultHistory = History{Raw: 2 * time.Hour, Minutes: 48 * time.Hour, Hours: 30 * 24 * time.Hour, Checks: 24 * time.Hour}

// SeedStats counts what was written.
type SeedStats struct {
	Devices, RawSamples, MinuteBuckets, HourBuckets, Checks int
}

// SeqAt is the sample sequence number for a step: unique per device, metric
// and time, and identical whether the step was backfilled or sent live, so
// overlaps are dropped as duplicates.
func SeqAt(t time.Time) int64 { return t.Unix() / int64(Step/time.Second) }

type agg struct {
	sum, min, max float64
	n             int64
}

func (a *agg) add(v float64, weight int64) {
	if a.n == 0 {
		a.min, a.max = v, v
	}
	a.sum += v * float64(weight)
	a.min, a.max = math.Min(a.min, v), math.Max(a.max, v)
	a.n += weight
}

func (a *agg) merge(p store.Point) {
	if a.n == 0 {
		a.min, a.max = p.Min, p.Max
	}
	a.sum += p.Avg * float64(p.Count)
	a.min, a.max = math.Min(a.min, p.Min), math.Max(a.max, p.Max)
	a.n += p.Count
}

func (a agg) point(t time.Time) store.Point {
	return store.Point{T: t, Avg: a.sum / float64(a.n), Min: a.min, Max: a.max, Count: a.n}
}

func metricNames() []string {
	defs := metrics.Builtin()
	out := make([]string, len(defs))
	for i, d := range defs {
		out[i] = d.Name
	}
	return out
}

// SeedFleet replaces any synthetic devices with the fleet above, with
// history ending at now. Real (non-synthetic) devices are never touched.
func SeedFleet(ctx context.Context, st *store.Store, now time.Time, h History) (SeedStats, error) {
	var stats SeedStats
	existing, err := st.ListDevices(ctx)
	if err != nil {
		return stats, err
	}
	for _, d := range existing {
		if d.Synthetic {
			if err := st.DeleteDevice(ctx, d.ID); err != nil {
				return stats, err
			}
		}
	}
	end := now.UTC().Truncate(Step)
	for _, d := range Fleet {
		if err := st.CreateDevice(ctx, store.Device{
			ID: d.ID, Label: d.Label, Platform: d.Platform, Synthetic: true, SampleIntervalSec: int(Step / time.Second),
			// Registered when its seeded history begins, so uptime and the
			// registration date agree with the charts.
			CreatedAt: end.Add(-h.Hours).Truncate(time.Hour),
			// The token is discarded: synthetic devices cannot authenticate.
			TokenHash: ids.HashToken(ids.NewToken(ids.AgentTokenPrefix)),
		}); err != nil {
			return stats, fmt.Errorf("creating %s: %w", d.Label, err)
		}
		stats.Devices++
	}
	for _, tg := range Targets {
		if _, err := st.UpsertTarget(ctx, store.Target{ID: tg.ID, DeviceID: tg.DeviceID, Name: tg.Name, URL: tg.URL, Enabled: true, TimeoutMS: 5000}); err != nil {
			return stats, fmt.Errorf("creating target %s: %w", tg.Name, err)
		}
	}
	err = st.BulkLoad(ctx, func() error {
		for _, d := range Fleet {
			if err := seedRollups(ctx, st, d, end, h, &stats); err != nil {
				return err
			}
			if err := seedRaw(ctx, st, d, end, h, &stats); err != nil {
				return err
			}
		}
		return nil
	})
	return stats, err
}

// seedRollups writes minute buckets (from every 5 s step) for the Minutes
// span and hour buckets for the Hours span. Recent hours are built from
// the minute buckets so both tiers agree; older hours sample once a minute.
func seedRollups(ctx context.Context, st *store.Store, d Device, end time.Time, h History, stats *SeedStats) error {
	rawStart := end.Add(-h.Raw).Truncate(time.Minute)
	minuteStart := end.Add(-h.Minutes).Truncate(time.Hour)
	hourStart := end.Add(-h.Hours).Truncate(time.Hour)
	names := metricNames()

	minutes := map[string][]store.Point{}
	hours := map[string][]store.Point{}
	hourAgg := map[string]*agg{}
	curHour := time.Time{}
	flushHour := func() {
		for _, m := range names {
			if a := hourAgg[m]; a != nil && a.n > 0 {
				hours[m] = append(hours[m], a.point(curHour))
			}
		}
		hourAgg = map[string]*agg{}
	}
	addHour := func(t time.Time, m string, p store.Point) {
		if hr := t.Truncate(time.Hour); !hr.Equal(curHour) {
			flushHour()
			curHour = hr
		}
		if hourAgg[m] == nil {
			hourAgg[m] = &agg{}
		}
		hourAgg[m].merge(p)
	}

	// Old hours: one sample a minute, weighted as twelve 5 s samples.
	for t := hourStart; t.Before(minuteStart); t = t.Add(time.Minute) {
		if !d.Online(t) {
			continue
		}
		vals := d.Values(t)
		for _, m := range names {
			v := vals[m]
			addHour(t, m, store.Point{Avg: v, Min: v, Max: v, Count: int64(time.Minute / Step)})
		}
	}
	// Recent minutes, every step; hours aggregated from them. Minutes inside
	// the raw window are left to the rollup worker, which derives them from
	// the raw samples written below.
	for mt := minuteStart; mt.Before(end); mt = mt.Add(time.Minute) {
		accs := map[string]*agg{}
		for t := mt; t.Before(mt.Add(time.Minute)); t = t.Add(Step) {
			if !d.Online(t) || t.After(end) {
				continue
			}
			vals := d.Values(t)
			for _, m := range names {
				if accs[m] == nil {
					accs[m] = &agg{}
				}
				accs[m].add(vals[m], 1)
			}
		}
		for _, m := range names {
			a := accs[m]
			if a == nil {
				continue
			}
			p := a.point(mt)
			if mt.Before(rawStart) {
				minutes[m] = append(minutes[m], p)
			}
			addHour(mt, m, p)
		}
	}
	flushHour()

	for _, m := range names {
		if err := st.InsertRollups(ctx, d.ID, m, store.BucketMinute, minutes[m]); err != nil {
			return err
		}
		if err := st.InsertRollups(ctx, d.ID, m, store.BucketHour, hours[m]); err != nil {
			return err
		}
		stats.MinuteBuckets += len(minutes[m])
		stats.HourBuckets += len(hours[m])
	}
	return nil
}

// seedRaw writes raw samples for the raw window and check results for the
// check window as one stored batch, which also sets the heartbeat.
func seedRaw(ctx context.Context, st *store.Store, d Device, end time.Time, h History, stats *SeedStats) error {
	in := store.BatchInput{DeviceID: d.ID, BatchID: ids.NewUUID()}
	last := time.Time{}
	for t := end.Add(-h.Raw).Truncate(time.Minute); !t.After(end); t = t.Add(Step) {
		if !d.Online(t) {
			continue
		}
		last = t
		vals := d.Values(t)
		for _, m := range metricNames() {
			in.Samples = append(in.Samples, store.SampleRow{Metric: m, ObservedAt: t, Seq: SeqAt(t), Value: vals[m]})
		}
	}
	for _, tg := range Targets {
		if tg.DeviceID != d.ID {
			continue
		}
		for t := end.Add(-h.Checks).Truncate(CheckEvery); !t.After(end); t = t.Add(CheckEvery) {
			if !d.Online(t) {
				continue
			}
			c := tg.Check(t)
			in.Checks = append(in.Checks, store.CheckRow{ID: ids.NewUUID(), TargetID: c.TargetID, ObservedAt: t, Seq: c.Seq,
				Success: c.Success, StatusCode: c.StatusCode, LatencyMS: c.LatencyMS, Error: c.Error})
		}
	}
	if last.IsZero() {
		return nil
	}
	rep := d.Report(last)
	in.ReceivedAt = last
	in.Status = liveness.FromReport(rep)
	started := rep.StartedAt
	in.Agent = &store.AgentStatus{DeviceID: d.ID, AgentVersion: rep.Version, ReportedState: rep.State, BufferDepth: rep.BufferDepth, StartedAt: &started, UpdatedAt: last}
	res, err := st.InsertBatch(ctx, in)
	if err != nil {
		return fmt.Errorf("seeding %s: %w", d.Label, err)
	}
	stats.RawSamples += len(res.NewSamples)
	stats.Checks += len(res.NewChecks)
	return nil
}
