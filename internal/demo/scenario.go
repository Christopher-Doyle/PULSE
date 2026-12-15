// Package demo generates the SYNTHETIC demo fleet for `pulse-server demo`.
//
// Every value is a pure function of (device, metric, time) and a fixed seed:
// there is no random state, so the backfilled history and the live feed
// come from the same curves and every run of the demo shows the same shapes
// at the same wall-clock times. Nothing here is real telemetry; devices
// are stored with synthetic=1 and the UI and exports label them as such.
package demo

import (
	"math"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/metrics"
)

// Seed fixes the noise. Changing it changes every synthetic curve.
const Seed uint64 = 0x50554C5345_2026

// Step is the synthetic sample period.
const Step = 5 * time.Second

// CheckEvery is the synthetic health-check period.
const CheckEvery = 30 * time.Second

const gib = 1 << 30

// Device describes one synthetic machine and the scenario it plays.
type Device struct {
	ID       string
	Label    string
	Platform string
	Index    uint64
	MemTotal float64 // bytes
	DiskTot  float64 // bytes
	CPUBase  float64 // percent, daily mean
	CPUAmp   float64 // diurnal swing
	MemBase  float64 // percent
	DiskPct  func(t time.Time) float64
	// Scenario hooks; nil means "never".
	Offline  func(t time.Time) bool
	CPUSpike func(t time.Time) (float64, bool)
	Degraded func(t time.Time) bool
}

// Target is a synthetic service check.
type Target struct {
	ID       string
	DeviceID string
	Name     string
	URL      string
	Index    uint64
	// FailRate is the background failure probability per check.
	FailRate float64
	// Outage reports scheduled failure windows (the flaky check).
	Outage func(t time.Time) bool
}

// cycle returns how far t is into a repeating period, from a fixed origin
// so the phase does not depend on when the demo was started.
func cycle(t time.Time, period time.Duration) time.Duration {
	return time.Duration(t.UnixNano() % int64(period))
}

var diskOrigin = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// Fleet is the synthetic fleet. IDs are fixed so dashboard URLs stay valid
// across demo restarts.
var Fleet = []Device{
	{
		ID: "5e1f0000-0000-4000-8000-000000000001", Label: "demo-workstation", Platform: "windows", Index: 1,
		MemTotal: 32 * gib, DiskTot: 1000e9, CPUBase: 18, CPUAmp: 14, MemBase: 52,
		DiskPct: func(time.Time) float64 { return 46 },
	},
	{
		// Disk filling: grows about 0.6 points a day, saw-toothing at 94% as
		// if an old backup set were pruned.
		ID: "5e1f0000-0000-4000-8000-000000000002", Label: "demo-nas", Platform: "linux", Index: 2,
		MemTotal: 8 * gib, DiskTot: 8000e9, CPUBase: 7, CPUAmp: 3, MemBase: 38,
		DiskPct: func(t time.Time) float64 {
			days := t.Sub(diskOrigin).Hours() / 24
			return 70 + math.Mod(days*0.6+24, 24)
		},
	},
	{
		// CPU spike every 20 minutes: four minutes pinned above 90%, then
		// two minutes at 82-86% (between an alert's fire and clear levels,
		// which exercises hysteresis), then back to baseline.
		ID: "5e1f0000-0000-4000-8000-000000000003", Label: "demo-build-runner", Platform: "linux", Index: 3,
		MemTotal: 16 * gib, DiskTot: 512e9, CPUBase: 22, CPUAmp: 8, MemBase: 44,
		DiskPct: func(time.Time) float64 { return 63 },
		CPUSpike: func(t time.Time) (float64, bool) {
			switch c := cycle(t, 20*time.Minute); {
			case c < 4*time.Minute:
				return 95, true
			case c < 6*time.Minute:
				return 84, true
			}
			return 0, false
		},
	},
	{
		// Degraded for three minutes every 45: the agent reports a backlog.
		ID: "5e1f0000-0000-4000-8000-000000000004", Label: "demo-media-pi", Platform: "linux", Index: 4,
		MemTotal: 4 * gib, DiskTot: 128e9, CPUBase: 12, CPUAmp: 6, MemBase: 61,
		DiskPct:  func(time.Time) float64 { return 71 },
		Degraded: func(t time.Time) bool { return cycle(t, 45*time.Minute) < 3*time.Minute },
	},
	{
		// Offline for six minutes every half hour (lid closed), then recovers
		// with a fresh agent start, so CPU shows a warm-up after each return.
		ID: "5e1f0000-0000-4000-8000-000000000005", Label: "demo-laptop", Platform: "darwin", Index: 5,
		MemTotal: 16 * gib, DiskTot: 512e9, CPUBase: 14, CPUAmp: 10, MemBase: 57,
		DiskPct: func(time.Time) float64 { return 58 },
		Offline: func(t time.Time) bool { return cycle(t, 30*time.Minute) < 6*time.Minute },
	},
	{
		ID: "5e1f0000-0000-4000-8000-000000000006", Label: "demo-homelab-vm", Platform: "linux", Index: 6,
		MemTotal: 8 * gib, DiskTot: 256e9, CPUBase: 9, CPUAmp: 4, MemBase: 33,
		DiskPct: func(time.Time) float64 { return 39 },
	},
}

// Targets are the synthetic service checks. URLs use the reserved .invalid
// TLD: nothing is ever contacted.
var Targets = []Target{
	{
		ID: "5e1f0000-0000-4000-8000-0000000000a1", DeviceID: Fleet[1].ID, Name: "Photo library",
		URL: "http://photos.demo.invalid/health", Index: 1, FailRate: 0.04,
		// Flaky: fails for three minutes in every hour, plus background noise.
		Outage: func(t time.Time) bool { c := cycle(t, time.Hour); return c >= 40*time.Minute && c < 43*time.Minute },
	},
	{
		ID: "5e1f0000-0000-4000-8000-0000000000a2", DeviceID: Fleet[0].ID, Name: "Local Git server",
		URL: "http://git.demo.invalid/healthz", Index: 2,
	},
}

// splitmix64 is a fast, well-mixed hash used as deterministic noise.
func splitmix64(x uint64) uint64 {
	x += 0x9E3779B97F4A7C15
	x = (x ^ (x >> 30)) * 0xBF58476D1CE4E5B9
	x = (x ^ (x >> 27)) * 0x94D049BB133111EB
	return x ^ (x >> 31)
}

// unit is deterministic noise in [0, 1).
func unit(parts ...uint64) float64 {
	h := Seed
	for _, p := range parts {
		h = splitmix64(h ^ p)
	}
	return float64(h>>11) / (1 << 53)
}

// smooth is noise in [-1, 1] that varies gently: it interpolates between
// per-minute random anchors so curves look like load rather than static.
func smooth(dev, metric uint64, t time.Time) float64 {
	m := t.Unix() / 60
	f := float64(t.Unix()%60) / 60
	a, b := unit(dev, metric, uint64(m)), unit(dev, metric, uint64(m+1))
	f = f * f * (3 - 2*f)
	return 2*(a+(b-a)*f) - 1
}

func jitter(dev, metric uint64, t time.Time) float64 {
	return 2*unit(dev, metric, uint64(t.Unix()), 7) - 1
}

// diurnal peaks mid-afternoon UTC.
func diurnal(t time.Time) float64 {
	h := float64(t.Hour()) + float64(t.Minute())/60
	return math.Sin(2 * math.Pi * (h - 8) / 24)
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

// Metric indices for noise streams.
const (
	nCPU = iota + 1
	nMem
	nDisk
	nCheck
	nLatency
)

// Online reports whether the device delivers data at t.
func (d Device) Online(t time.Time) bool { return d.Offline == nil || !d.Offline(t) }

// Values returns every built-in metric for the device at t.
func (d Device) Values(t time.Time) map[string]float64 {
	cpu := d.CPUBase + d.CPUAmp*diurnal(t) + 6*smooth(d.Index, nCPU, t) + 2*jitter(d.Index, nCPU, t)
	if d.CPUSpike != nil {
		if v, ok := d.CPUSpike(t); ok {
			cpu = v + 2.5*jitter(d.Index, nCPU, t)
		}
	}
	mem := d.MemBase + 4*diurnal(t.Add(-time.Hour)) + 3*smooth(d.Index, nMem, t)
	disk := d.DiskPct(t) + 0.05*smooth(d.Index, nDisk, t)
	cpu, mem, disk = clamp(cpu, 0.5, 100), clamp(mem, 1, 99), clamp(disk, 1, 99.9)
	return map[string]float64{
		metrics.CPUUtilisation:    round(cpu, 2),
		metrics.MemoryUtilisation: round(mem, 2),
		metrics.MemoryUsed:        math.Round(mem / 100 * d.MemTotal),
		metrics.MemoryTotal:       d.MemTotal,
		metrics.DiskUtilisation:   round(disk, 2),
		metrics.DiskUsed:          math.Round(disk / 100 * d.DiskTot),
		metrics.DiskTotal:         d.DiskTot,
	}
}

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

// StartedAt is when the device's synthetic agent last started at or before
// t: the end of the latest offline window, or a fixed point three days back.
func (d Device) StartedAt(t time.Time) time.Time {
	if d.Offline != nil {
		for back := time.Duration(0); back < 24*time.Hour; back += Step {
			if d.Offline(t.Add(-back)) {
				return t.Add(-back + Step).Truncate(Step)
			}
		}
	}
	return t.Truncate(24 * time.Hour).Add(-72 * time.Hour)
}

// Report is the synthetic agent self-report at t.
func (d Device) Report(t time.Time) *api.AgentReport {
	r := &api.AgentReport{Version: "demo", State: api.StatusHealthy, StartedAt: d.StartedAt(t)}
	if d.Degraded != nil && d.Degraded(t) {
		r.State, r.BufferDepth = api.StatusDegraded, 12
	}
	return r
}

// Check is the synthetic check result at t.
func (tg Target) Check(t time.Time) api.HealthCheckResult {
	r := api.HealthCheckResult{TargetID: tg.ID, ObservedAt: t, Seq: 0}
	fail := (tg.Outage != nil && tg.Outage(t)) || unit(tg.Index, nCheck, uint64(t.Unix())) < tg.FailRate
	if fail {
		r.Error = "timeout"
		if unit(tg.Index, nCheck, uint64(t.Unix()), 1) < 0.3 {
			code := 503
			r.StatusCode, r.Error = &code, "http_status"
			lat := int64(40 + 60*unit(tg.Index, nLatency, uint64(t.Unix())))
			r.LatencyMS = &lat
		}
		return r
	}
	code := 200
	lat := int64(18 + 30*unit(tg.Index, nLatency, uint64(t.Unix())) + 10*(1+diurnal(t)))
	r.Success, r.StatusCode, r.LatencyMS = true, &code, &lat
	return r
}
