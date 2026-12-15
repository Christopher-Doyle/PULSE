package series

import (
	"reflect"
	"testing"
	"time"
)

var base = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

func at(sec int) time.Time { return base.Add(time.Duration(sec) * time.Second) }

func TestGaps(t *testing.T) {
	cont := RawContinuity(5 * time.Second) // 30 s
	cases := []struct {
		name     string
		ts       []time.Time
		from, to time.Time
		want     []Gap
	}{
		{"no data is one gap", nil, at(0), at(60), []Gap{{at(0), at(60)}}},
		{"continuous", []time.Time{at(0), at(5), at(10), at(40)}, at(0), at(45), nil},
		{"interior gap", []time.Time{at(0), at(5), at(100), at(105)}, at(0), at(110), []Gap{{at(5), at(100)}}},
		{"leading and trailing", []time.Time{at(100), at(105)}, at(0), at(300), []Gap{{at(0), at(100)}, {at(105), at(300)}}},
		{"exactly at threshold is continuous", []time.Time{at(0), at(30)}, at(0), at(30), nil},
		{"empty range", []time.Time{at(0)}, at(10), at(10), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Gaps(c.ts, c.from, c.to, cont)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("Gaps = %v, want %v", got, c.want)
			}
		})
	}
}

func TestBucketGapsDetectSingleMissingBucket(t *testing.T) {
	ts := []time.Time{at(0), at(60), at(180)} // 120 missing
	got := Gaps(ts, at(0), at(240), BucketContinuity(time.Minute))
	want := []Gap{{at(60), at(180)}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestRawContinuityMatchesLivenessRule(t *testing.T) {
	if got := RawContinuity(5 * time.Second); got != 30*time.Second {
		t.Fatalf("RawContinuity(5s) = %v, want 30s (3 × 5 s + 15 s)", got)
	}
}
