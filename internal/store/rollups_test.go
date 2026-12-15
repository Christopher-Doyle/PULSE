package store

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/ids"
	"github.com/Christopher-Doyle/PULSE/internal/metrics"
)

func insert(t *testing.T, s *Store, devID string, rows []SampleRow) {
	t.Helper()
	if _, err := s.InsertBatch(context.Background(), BatchInput{DeviceID: devID, BatchID: ids.NewUUID(), Samples: rows, ReceivedAt: t0, Status: "healthy"}); err != nil {
		t.Fatal(err)
	}
}

// PU-F06: minute and hour buckets hold correct avg/min/max/count.
func TestRollupCorrectness(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	d := mustDevice(t, s, "roll")
	// Minute 12:00 → values 10,20,30 ; minute 12:01 → 40 ; minute 12:03 → 0 (12:02 missing).
	insert(t, s, d.ID, []SampleRow{
		{Metric: metrics.CPUUtilisation, ObservedAt: t0, Seq: 1, Value: 10},
		{Metric: metrics.CPUUtilisation, ObservedAt: t0.Add(20 * time.Second), Seq: 2, Value: 20},
		{Metric: metrics.CPUUtilisation, ObservedAt: t0.Add(59*time.Second + 999*time.Millisecond), Seq: 3, Value: 30},
		{Metric: metrics.CPUUtilisation, ObservedAt: t0.Add(60 * time.Second), Seq: 4, Value: 40},
		{Metric: metrics.CPUUtilisation, ObservedAt: t0.Add(3 * time.Minute), Seq: 5, Value: 0},
	})
	now := t0.Add(5 * time.Minute)
	if _, err := s.Rollup(ctx, now, DefaultRollupWindow); err != nil {
		t.Fatal(err)
	}
	mins, err := s.QueryRollup(ctx, d.ID, metrics.CPUUtilisation, BucketMinute, t0, now, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(mins) != 3 {
		t.Fatalf("got %d minute buckets, want 3 (12:02 must stay missing, not zero): %+v", len(mins), mins)
	}
	want := []Point{
		{T: t0, Avg: 20, Min: 10, Max: 30, Count: 3},
		{T: t0.Add(time.Minute), Avg: 40, Min: 40, Max: 40, Count: 1},
		{T: t0.Add(3 * time.Minute), Avg: 0, Min: 0, Max: 0, Count: 1},
	}
	for i, w := range want {
		if !mins[i].T.Equal(w.T) || mins[i].Avg != w.Avg || mins[i].Min != w.Min || mins[i].Max != w.Max || mins[i].Count != w.Count {
			t.Errorf("bucket %d = %+v, want %+v", i, mins[i], w)
		}
	}
	hours, err := s.QueryRollup(ctx, d.ID, metrics.CPUUtilisation, BucketHour, t0.Add(-time.Hour), now, 10)
	if err != nil || len(hours) != 1 {
		t.Fatalf("hours = %+v, %v", hours, err)
	}
	// Hour average is count-weighted: (10+20+30+40+0)/5 = 20.
	h := hours[0]
	if h.Count != 5 || math.Abs(h.Avg-20) > 1e-9 || h.Min != 0 || h.Max != 40 {
		t.Fatalf("hour bucket = %+v", h)
	}
}

func TestRollupIsIdempotentAndAbsorbsLateSamples(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	d := mustDevice(t, s, "late")
	insert(t, s, d.ID, []SampleRow{{Metric: metrics.MemoryUtilisation, ObservedAt: t0, Seq: 1, Value: 50}})
	now := t0.Add(2 * time.Minute)
	for i := 0; i < 2; i++ {
		if _, err := s.Rollup(ctx, now, DefaultRollupWindow); err != nil {
			t.Fatal(err)
		}
	}
	// A buffered sample for the same minute arrives late.
	insert(t, s, d.ID, []SampleRow{{Metric: metrics.MemoryUtilisation, ObservedAt: t0.Add(30 * time.Second), Seq: 2, Value: 70}})
	if _, err := s.Rollup(ctx, now, DefaultRollupWindow); err != nil {
		t.Fatal(err)
	}
	mins, _ := s.QueryRollup(ctx, d.ID, metrics.MemoryUtilisation, BucketMinute, t0, now, 10)
	if len(mins) != 1 || mins[0].Count != 2 || mins[0].Avg != 60 {
		t.Fatalf("bucket after late sample = %+v, want count 2 avg 60", mins)
	}
}

// PU-N03: retention purges each tier at its own horizon.
func TestPurgeRetention(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	d := mustDevice(t, s, "ret")
	old := t0.Add(-30 * time.Hour)
	insert(t, s, d.ID, []SampleRow{
		{Metric: metrics.CPUUtilisation, ObservedAt: old, Seq: 1, Value: 1},
		{Metric: metrics.CPUUtilisation, ObservedAt: t0, Seq: 2, Value: 2},
	})
	if err := s.InsertRollups(ctx, d.ID, metrics.CPUUtilisation, BucketMinute, []Point{
		{T: t0.Add(-8 * 24 * time.Hour), Avg: 1, Min: 1, Max: 1, Count: 1},
		{T: t0.Add(-1 * time.Hour), Avg: 1, Min: 1, Max: 1, Count: 1},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertRollups(ctx, d.ID, metrics.CPUUtilisation, BucketHour, []Point{
		{T: t0.Add(-31 * 24 * time.Hour), Avg: 1, Min: 1, Max: 1, Count: 60},
		{T: t0.Add(-10 * 24 * time.Hour), Avg: 1, Min: 1, Max: 1, Count: 60},
	}); err != nil {
		t.Fatal(err)
	}
	st, err := s.Purge(ctx, t0.Add(time.Minute), Retention{RawHours: 24, MinuteDays: 7, HourDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	if st.Samples != 1 || st.MinuteRollup != 1 || st.HourRollup != 1 {
		t.Fatalf("purge stats = %+v, want one row from each tier", st)
	}
	raw, _ := s.QueryRaw(ctx, d.ID, metrics.CPUUtilisation, old.Add(-time.Hour), t0.Add(time.Hour), 10)
	if len(raw) != 1 || raw[0].Avg != 2 {
		t.Fatalf("raw after purge = %+v", raw)
	}
}

func TestPurgeAllMetricsKeepsDevices(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	d := mustDevice(t, s, "purge")
	insert(t, s, d.ID, cpuSamples(t0, 12, 1))
	if _, err := s.Rollup(ctx, t0.Add(2*time.Minute), DefaultRollupWindow); err != nil {
		t.Fatal(err)
	}
	st, err := s.PurgeAllMetrics(ctx)
	if err != nil || st.Samples != 12 || st.MinuteRollup == 0 {
		t.Fatalf("stats %+v err %v", st, err)
	}
	if _, err := s.GetDevice(ctx, d.ID); err != nil {
		t.Fatal("device must survive a metrics purge")
	}
	stor, err := s.Storage(ctx)
	if err != nil || stor.RawSamples != 0 || stor.Rollups != 0 || stor.UsedBytes <= 0 {
		t.Fatalf("storage after purge = %+v, %v", stor, err)
	}
}

func TestUptimeMinutes(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	d := mustDevice(t, s, "up")
	insert(t, s, d.ID, []SampleRow{
		{Metric: metrics.MemoryUtilisation, ObservedAt: t0, Seq: 1, Value: 1},
		{Metric: metrics.MemoryUtilisation, ObservedAt: t0.Add(10 * time.Second), Seq: 2, Value: 1},
		{Metric: metrics.MemoryUtilisation, ObservedAt: t0.Add(5 * time.Minute), Seq: 3, Value: 1},
	})
	n, err := s.UptimeMinutes(ctx, d.ID, metrics.MemoryUtilisation, t0, t0.Add(10*time.Minute))
	if err != nil || n != 2 {
		t.Fatalf("uptime minutes = %d, %v; want 2", n, err)
	}
}

// Uptime must survive raw retention shorter than its 24 h window: minutes
// whose raw samples were purged still count through their minute buckets.
func TestUptimeMinutesCountsRollupsAfterRawIsPurged(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	d := mustDevice(t, s, "rolled")
	var pts []Point
	for i := range 3 {
		pts = append(pts, Point{T: t0.Add(time.Duration(i) * time.Minute), Avg: 1, Min: 1, Max: 1, Count: 12})
	}
	if err := s.InsertRollups(ctx, d.ID, metrics.MemoryUtilisation, 60, pts); err != nil {
		t.Fatal(err)
	}
	// One minute is in both tiers; another only has raw samples so far.
	insert(t, s, d.ID, []SampleRow{
		{Metric: metrics.MemoryUtilisation, ObservedAt: t0.Add(2*time.Minute + 5*time.Second), Seq: 1, Value: 1},
		{Metric: metrics.MemoryUtilisation, ObservedAt: t0.Add(3*time.Minute + 5*time.Second), Seq: 2, Value: 1},
	})
	n, err := s.UptimeMinutes(ctx, d.ID, metrics.MemoryUtilisation, t0, t0.Add(10*time.Minute))
	if err != nil || n != 4 {
		t.Fatalf("uptime minutes = %d, %v; want 4", n, err)
	}
}

func TestCreateDeviceKeepsAGivenCreationTime(t *testing.T) {
	ctx := context.Background()
	now := t0
	s := newTestStore(t, &now)
	d := Device{ID: ids.NewUUID(), Label: "old", TokenHash: ids.HashToken(ids.NewToken(ids.AgentTokenPrefix)), CreatedAt: t0.Add(-72 * time.Hour)}
	if err := s.CreateDevice(ctx, d); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetDevice(ctx, d.ID)
	if err != nil || !got.CreatedAt.Equal(d.CreatedAt) {
		t.Fatalf("created_at = %v, %v; want %v", got.CreatedAt, err, d.CreatedAt)
	}
}
