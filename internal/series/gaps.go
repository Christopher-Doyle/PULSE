// Package series holds pure time-series helpers: gap detection and
// projections. Missing data is always reported as a gap, never filled in.
package series

import "time"

// Gap is an interval with no data.
type Gap struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// Gaps returns the intervals in [from, to) not covered by data, given the
// sorted timestamps of the points and the largest spacing that still counts
// as continuous (maxDelta). A leading gap is reported when the first point
// is more than maxDelta after from, and a trailing gap when the last point
// is more than maxDelta before to. With no points the whole range is a gap.
//
// For bucketed data the timestamps are bucket starts and maxDelta is the
// bucket size, so any missing bucket is a gap.
func Gaps(ts []time.Time, from, to time.Time, maxDelta time.Duration) []Gap {
	if !to.After(from) {
		return nil
	}
	if len(ts) == 0 {
		return []Gap{{From: from, To: to}}
	}
	var out []Gap
	if ts[0].Sub(from) > maxDelta {
		out = append(out, Gap{From: from, To: ts[0]})
	}
	for i := 1; i < len(ts); i++ {
		if ts[i].Sub(ts[i-1]) > maxDelta {
			out = append(out, Gap{From: ts[i-1], To: ts[i]})
		}
	}
	if last := ts[len(ts)-1]; to.Sub(last) > maxDelta {
		out = append(out, Gap{From: last, To: to})
	}
	return out
}

// RawContinuity is the largest spacing between raw samples that still counts
// as continuous: the liveness window (3 × sample period + 15 s).
func RawContinuity(samplePeriod time.Duration) time.Duration {
	return 3*samplePeriod + 15*time.Second
}

// BucketContinuity tolerates exactly one bucket between bucket starts; any
// missing bucket is a gap.
func BucketContinuity(bucket time.Duration) time.Duration {
	return bucket
}
