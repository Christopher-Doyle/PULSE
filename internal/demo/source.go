package demo

import (
	"context"
	"log/slog"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/ids"
	"github.com/Christopher-Doyle/PULSE/internal/ingest"
	"github.com/Christopher-Doyle/PULSE/internal/metrics"
	"github.com/Christopher-Doyle/PULSE/internal/store"
)

// maxCatchUp bounds how much missed time one tick replays (for example after
// the host slept); older steps are skipped and show as a gap, as they would
// for a real agent whose buffer overflowed.
const maxCatchUp = 10 * time.Minute

// Source feeds the synthetic fleet through the ingest pipeline, exactly as
// agent batches would arrive, so alerts and the live stream see real
// traffic shapes. It never opens a network connection.
type Source struct {
	Ingest *ingest.Service
	Store  *store.Store
	Now    func() time.Time
	Log    *slog.Logger
	// Tick is how often the source checks for due steps (default 1 s).
	Tick time.Duration

	devices map[string]store.Device
	last    map[string]time.Time
}

// Start prepares the source to continue from the seeded history ending at end.
func (s *Source) Start(ctx context.Context, end time.Time) error {
	if s.Now == nil {
		s.Now = time.Now
	}
	if s.Log == nil {
		s.Log = slog.Default()
	}
	if s.Tick <= 0 {
		s.Tick = time.Second
	}
	s.devices, s.last = map[string]store.Device{}, map[string]time.Time{}
	for _, d := range Fleet {
		dev, err := s.Store.GetDevice(ctx, d.ID)
		if err != nil {
			return err
		}
		s.devices[d.ID] = dev
		s.last[d.ID] = end.UTC().Truncate(Step)
	}
	return nil
}

// Step sends every step that is due up to now and returns the number of
// samples accepted.
func (s *Source) Step(ctx context.Context) (int, error) {
	now := s.Now().UTC().Truncate(Step)
	total := 0
	for _, d := range Fleet {
		from := s.last[d.ID]
		if now.Sub(from) > maxCatchUp {
			from = now.Add(-maxCatchUp)
		}
		var batch api.IngestBatch
		flush := func(at time.Time) error {
			if len(batch.Samples) == 0 && len(batch.HealthChecks) == 0 {
				return nil
			}
			batch.DeviceID, batch.BatchID, batch.Agent = d.ID, ids.NewUUID(), d.Report(at)
			res, err := s.Ingest.IngestTrusted(ctx, s.devices[d.ID], batch)
			batch = api.IngestBatch{}
			total += res.Accepted
			return err
		}
		var lastStep time.Time
		for t := from.Add(Step); !t.After(now); t = t.Add(Step) {
			if !d.Online(t) {
				continue
			}
			vals := d.Values(t)
			for _, m := range metrics.Builtin() {
				batch.Samples = append(batch.Samples, api.Sample{Name: m.Name, Unit: m.Unit, Value: vals[m.Name], ObservedAt: t, Seq: SeqAt(t)})
			}
			if t.Truncate(CheckEvery).Equal(t) {
				for _, tg := range Targets {
					if tg.DeviceID == d.ID {
						batch.HealthChecks = append(batch.HealthChecks, tg.Check(t))
					}
				}
			}
			lastStep = t
			if len(batch.Samples)+len(metrics.Builtin()) > api.MaxBatchSamples {
				if err := flush(t); err != nil {
					return total, err
				}
			}
		}
		if !lastStep.IsZero() {
			if err := flush(lastStep); err != nil {
				return total, err
			}
		}
		s.last[d.ID] = now
	}
	return total, nil
}

// Run steps until ctx ends.
func (s *Source) Run(ctx context.Context) {
	t := time.NewTicker(s.Tick)
	defer t.Stop()
	for {
		if _, err := s.Step(ctx); err != nil && ctx.Err() == nil {
			s.Log.Error("synthetic source step failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
