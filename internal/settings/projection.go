package settings

// Approximate on-disk cost per stored row, including primary-key and
// secondary index entries. These are initial estimates from the schema; the
// projection is an estimate, not a guarantee.
const (
	BytesPerRawSample   = 110
	BytesPerRollupRow   = 120
	BytesPerHealthCheck = 140
	// MetricsPerDevice is the number of metrics a standard agent reports.
	MetricsPerDevice = 7
)

// ProjectionInput describes the steady-state workload.
type ProjectionInput struct {
	// SampleIntervalsSec has one entry per device.
	SampleIntervalsSec []int
	// ProbesPerDevice is the number of health checks per device per interval.
	ProbesPerDevice int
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
		r.PerMinuteDay += 60*24*MetricsPerDevice*BytesPerRollupRow + perHour*24*int64(in.ProbesPerDevice)*BytesPerHealthCheck
		r.PerHourDay += 24 * MetricsPerDevice * BytesPerRollupRow
	}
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
