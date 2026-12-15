// Package maintenance runs the server's periodic housekeeping: rollups,
// retention purges and the storage quota check.
package maintenance

import (
	"context"
	"log/slog"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/settings"
	"github.com/Christopher-Doyle/PULSE/internal/store"
)

// QuotaGate is told when storage crosses the quota (the ingest service).
type QuotaGate interface {
	SetQuotaExceeded(bool)
	QuotaExceeded() bool
}

// quotaResume is the fraction of the quota storage must fall below before
// ingest is accepted again, so the gate does not flap at the boundary.
const quotaResume = 0.95

// Worker is the housekeeping loop. Zero intervals take the defaults.
type Worker struct {
	Store    *store.Store
	Settings *settings.Service
	Quota    QuotaGate
	Log      *slog.Logger
	Now      func() time.Time
	// OnRollup reports each rollup attempt (readiness reporting).
	OnRollup func(at time.Time, err error)

	// Interval between rollups (default one minute).
	Interval time.Duration
	// PurgeEvery is the minimum time between retention purges (default ten minutes).
	PurgeEvery time.Duration

	lastPurge time.Time
}

func (w *Worker) defaults() {
	if w.Interval <= 0 {
		w.Interval = time.Minute
	}
	if w.PurgeEvery <= 0 {
		w.PurgeEvery = 10 * time.Minute
	}
	if w.Now == nil {
		w.Now = time.Now
	}
	if w.Log == nil {
		w.Log = slog.Default()
	}
}

// RunOnce performs one housekeeping pass. Each step runs even if an earlier
// one failed; the first error is returned.
func (w *Worker) RunOnce(ctx context.Context) error {
	w.defaults()
	now := w.Now()
	var first error
	keep := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}

	started := time.Now()
	rs, err := w.Store.Rollup(ctx, now, store.DefaultRollupWindow)
	w.Log.Debug("rollup", "took_ms", time.Since(started).Milliseconds(), "minute_buckets", rs.MinuteBuckets, "hour_buckets", rs.HourBuckets)
	if w.OnRollup != nil {
		w.OnRollup(now, err)
	}
	if err != nil {
		w.Log.Error("rollup failed", "err", err)
	}
	keep(err)

	if w.lastPurge.IsZero() || now.Sub(w.lastPurge) >= w.PurgeEvery {
		stats, err := w.Store.Purge(ctx, now, w.Settings.Get().Retention())
		if err != nil {
			w.Log.Error("retention purge failed", "err", err)
		} else {
			w.lastPurge = now
			if stats.Total() > 0 {
				w.Log.Info("retention purge", "rows", stats.Total())
			}
		}
		keep(err)
	}

	keep(w.checkQuota(ctx))
	return first
}

func (w *Worker) checkQuota(ctx context.Context) error {
	st, err := w.Store.Storage(ctx)
	if err != nil {
		w.Log.Error("storage check failed", "err", err)
		return err
	}
	quota := w.Settings.Get().QuotaBytes()
	was := w.Quota.QuotaExceeded()
	switch {
	case !was && st.UsedBytes >= quota:
		w.Quota.SetQuotaExceeded(true)
		w.Log.Warn("storage quota reached; ingest paused until data ages out or the quota is raised",
			"used_bytes", st.UsedBytes, "quota_bytes", quota)
	case was && float64(st.UsedBytes) < quotaResume*float64(quota):
		w.Quota.SetQuotaExceeded(false)
		w.Log.Info("storage below quota; ingest resumed", "used_bytes", st.UsedBytes, "quota_bytes", quota)
	}
	return nil
}

// Run calls RunOnce immediately and then every Interval until ctx ends.
func (w *Worker) Run(ctx context.Context) {
	w.defaults()
	_ = w.RunOnce(ctx)
	t := time.NewTicker(w.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = w.RunOnce(ctx)
		}
	}
}
