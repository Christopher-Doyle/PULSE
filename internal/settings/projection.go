package settings

// Approximate on-disk cost per stored row, including primary-key and
// secondary index entries. They were calibrated by filling a database with
// the synthetic demo and dividing used bytes by row counts (see
// docs/benchmark.md); the projection is an estimate, not a guarantee.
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

// ProjectBytes estimates the steady-state database size for a workload
// under the given retention once every tier has filled.
func ProjectBytes(in ProjectionInput, v Values) int64 {
	var total int64
	for _, iv := range in.SampleIntervalsSec {
		if iv <= 0 {
			continue
		}
		perHour := int64(3600 / iv)
		raw := perHour * int64(v.RetentionRawHours) * MetricsPerDevice * BytesPerRawSample
		minute := int64(60*24*v.RetentionMinuteDays) * MetricsPerDevice * BytesPerRollupRow
		hour := int64(24*v.RetentionHourDays) * MetricsPerDevice * BytesPerRollupRow
		checks := perHour * 24 * int64(v.RetentionMinuteDays) * int64(in.ProbesPerDevice) * BytesPerHealthCheck
		total += raw + minute + hour + checks
	}
	return total
}
