// Package collector turns operating-system counters into PULSE samples.
//
// It reads exactly three things: aggregate CPU time counters, physical
// memory totals and the size of one explicitly selected volume. It never
// lists processes, reads files, runs commands or needs elevated rights
// (PU-N01). The conversions are pure functions so they can be tested
// without touching the host.
package collector

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/metrics"
)

// CPUTimes are cumulative CPU time counters in seconds, summed over all
// logical processors.
type CPUTimes struct {
	User, System, Idle, Nice, Iowait, Irq, Softirq, Steal float64
}

func (t CPUTimes) total() float64 {
	// Guest time is already counted in User and Nice on Linux, so it is not
	// added again.
	return t.User + t.System + t.Idle + t.Nice + t.Iowait + t.Irq + t.Softirq + t.Steal
}

func (t CPUTimes) idle() float64 { return t.Idle + t.Iowait }

// CPUPercent is the share of time the CPUs were busy between two readings.
// It reports false when the interval holds no time or a counter went
// backwards (a reset), so the caller records nothing rather than a guess.
func CPUPercent(prev, cur CPUTimes) (float64, bool) {
	dt := cur.total() - prev.total()
	di := cur.idle() - prev.idle()
	if dt <= 0 || di < 0 || di > dt {
		return 0, false
	}
	return clampPercent((dt - di) / dt * 100), true
}

// UsedPercent is used / total × 100. It reports false when the total is
// zero, because an unknown size is not a zero percent reading.
func UsedPercent(used, total uint64) (float64, bool) {
	if total == 0 || used > total {
		return 0, false
	}
	return clampPercent(float64(used) / float64(total) * 100), true
}

func clampPercent(v float64) float64 {
	return math.Max(0, math.Min(100, v))
}

// Source reads the host. System implements it with gopsutil; tests use a
// fake.
type Source interface {
	CPUTimes(ctx context.Context) (CPUTimes, error)
	Memory(ctx context.Context) (used, total uint64, err error)
	Disk(ctx context.Context, path string) (used, total uint64, err error)
}

// Collector produces one set of samples per call.
type Collector struct {
	src     Source
	volume  string
	prevCPU *CPUTimes
	seq     int64
}

// New returns a collector for the given volume (for example "/" or `C:\`).
func New(src Source, volume string) *Collector {
	return &Collector{src: src, volume: volume}
}

// Volume returns the selected volume.
func (c *Collector) Volume() string { return c.volume }

// WarmingUp reports whether the next Collect only establishes the CPU
// baseline.
func (c *Collector) WarmingUp() bool { return c.prevCPU == nil }

// Collect reads the host once. The first call records the CPU baseline and
// returns no CPU sample: utilisation needs two readings (warm-up). A source
// that fails is reported in the error and simply contributes no samples;
// nothing is filled in.
func (c *Collector) Collect(ctx context.Context, now time.Time) ([]api.Sample, error) {
	now = now.UTC().Truncate(time.Millisecond)
	var out []api.Sample
	var errs []error
	add := func(name, unit string, v float64, labels map[string]string) {
		c.seq++
		out = append(out, api.Sample{Name: name, Value: v, Unit: unit, ObservedAt: now, Seq: c.seq, Labels: labels})
	}

	if cur, err := c.src.CPUTimes(ctx); err != nil {
		errs = append(errs, fmt.Errorf("cpu: %w", err))
	} else {
		if c.prevCPU != nil {
			if p, ok := CPUPercent(*c.prevCPU, cur); ok {
				add(metrics.CPUUtilisation, metrics.UnitPercent, p, nil)
			}
		}
		c.prevCPU = &cur
	}

	if used, total, err := c.src.Memory(ctx); err != nil {
		errs = append(errs, fmt.Errorf("memory: %w", err))
	} else if p, ok := UsedPercent(used, total); ok {
		add(metrics.MemoryUtilisation, metrics.UnitPercent, p, nil)
		add(metrics.MemoryUsed, metrics.UnitBytes, float64(used), nil)
		add(metrics.MemoryTotal, metrics.UnitBytes, float64(total), nil)
	}

	if used, total, err := c.src.Disk(ctx, c.volume); err != nil {
		errs = append(errs, fmt.Errorf("disk %s: %w", c.volume, err))
	} else if p, ok := UsedPercent(used, total); ok {
		vol := map[string]string{"volume": volumeLabel(c.volume)}
		add(metrics.DiskUtilisation, metrics.UnitPercent, p, vol)
		add(metrics.DiskUsed, metrics.UnitBytes, float64(used), vol)
		add(metrics.DiskTotal, metrics.UnitBytes, float64(total), vol)
	}
	return out, errors.Join(errs...)
}

// volumeLabel keeps the label within the server's 64-character limit.
func volumeLabel(v string) string {
	if len(v) <= api.MaxLabelValueLen {
		return v
	}
	return "…" + v[len(v)-(api.MaxLabelValueLen-len("…")):]
}
