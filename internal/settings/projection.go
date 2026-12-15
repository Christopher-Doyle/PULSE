package settings

import (
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
)

// On-disk cost per stored row, including its index entries, measured with
// SQLite's dbstat on databases written by the load benchmark and by the
// demo (docs/benchmark.md): raw samples 239 bytes, rollup rows 252, health
// checks 225, and about 205 per accepted batch ID, which at the default 14
// samples a batch adds 15 per sample. The projection is an estimate, not a
// guarantee: page fill varies with the order rows arrive in.
const (
	BytesPerRawSample   = 255
	BytesPerRollupRow   = 250
	BytesPerHealthCheck = 225
	// MetricsPerDevice is the number of metrics a standard agent reports.
	MetricsPerDevice = 7
)

// ProjectionInput describes the steady-state workload.
type ProjectionInput struct {
	// SampleIntervalsSec has one entry per device.
	SampleIntervalsSec []int
	// Checks is the number of enabled service checks across all devices.
	// Each runs once per api.ProbeInterval, whatever the sample interval.
	Checks int
}

// Rates is the projected size per unit of each retention setting. The
// projection is linear in each, so a client can recompute it while the user
// edits retention without asking the server again.
type Rates struct {
	PerRawHour   int64 `json:"per_raw_hour"`
	PerMinuteDay int64 `json:"per_minute_day"`
	PerHourDay   int64 `json:"per_hour_day"`
}

// ProjectionRates sums the per-unit cost over every device. Health checks
// are kept as long as minute rollups, so they count per minute day.
func ProjectionRates(in ProjectionInput) Rates {
	var r Rates
	for _, iv := range in.SampleIntervalsSec {
		if iv <= 0 {
			continue
		}
		perHour := int64(3600 / iv)
		r.PerRawHour += perHour * MetricsPerDevice * BytesPerRawSample
		r.PerMinuteDay += 60 * 24 * MetricsPerDevice * BytesPerRollupRow
		r.PerHourDay += 24 * MetricsPerDevice * BytesPerRollupRow
	}
	checksPerDay := int64(24 * time.Hour / api.ProbeInterval)
	r.PerMinuteDay += checksPerDay * int64(max(in.Checks, 0)) * BytesPerHealthCheck
	return r
}

// Bytes is the projected size under the given retention.
func (r Rates) Bytes(v Values) int64 {
	return r.PerRawHour*int64(v.RetentionRawHours) + r.PerMinuteDay*int64(v.RetentionMinuteDays) + r.PerHourDay*int64(v.RetentionHourDays)
}

// ProjectBytes estimates the steady-state database size for a workload
// under the given retention once every tier has filled.
func ProjectBytes(in ProjectionInput, v Values) int64 {
	return ProjectionRates(in).Bytes(v)
}
