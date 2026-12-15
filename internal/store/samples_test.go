package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/ids"
	"github.com/Christopher-Doyle/PULSE/internal/metrics"
)

var t0 = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

func mustDevice(t *testing.T, s *Store, label string) Device {
	t.Helper()
	d := Device{ID: ids.NewUUID(), Label: label, TokenHash: ids.HashToken(ids.NewToken(ids.AgentTokenPrefix))}
	if err := s.CreateDevice(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	return d
}

func cpuSamples(start time.Time, n int, seq0 int64) []SampleRow {
	out := make([]SampleRow, n)
	for i := range out {
		out[i] = SampleRow{Metric: metrics.CPUUtilisation, ObservedAt: start.Add(time.Duration(i) * 5 * time.Second), Seq: seq0 + int64(i), Value: float64(10 + i)}
	}
	return out
}

// PU-F03: duplicate batches are idempotent.
func TestInsertBatchIsIdempotent(t *testing.T) {
	ctx := context.Background()
	now := t0
	s := newTestStore(t, &now)
	d := mustDevice(t, s, "alpha")
	in := BatchInput{DeviceID: d.ID, BatchID: ids.NewUUID(), Samples: cpuSamples(t0, 6, 1), ReceivedAt: t0, Status: "healthy"}
	res, err := s.InsertBatch(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted != 6 || res.Duplicates != 0 || len(res.NewSamples) != 6 {
		t.Fatalf("first insert = %+v", res)
	}
	// Retry under a new batch id with two extra samples.
	in.BatchID = ids.NewUUID()
	in.Samples = cpuSamples(t0, 8, 1)
	res, err = s.InsertBatch(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted != 2 || res.Duplicates != 6 || len(res.NewSamples) != 2 {
		t.Fatalf("retry insert = %+v, want 2 accepted / 6 duplicates", res)
	}
	pts, err := s.QueryRaw(ctx, d.ID, metrics.CPUUtilisation, t0, t0.Add(time.Hour), 100)
	if err != nil || len(pts) != 8 {
		t.Fatalf("stored %d points (%v), want 8", len(pts), err)
	}
	got, _ := s.GetDevice(ctx, d.ID)
	if got.LastSeen == nil || !got.LastSeen.Equal(t0) || got.Status != "healthy" {
		t.Fatalf("heartbeat not recorded: %+v", got)
	}
}

// Same time, different seq is a different sample (e.g. two volumes).
func TestSameTimestampDifferentSeqBothStored(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	d := mustDevice(t, s, "beta")
	res, err := s.InsertBatch(ctx, BatchInput{DeviceID: d.ID, ReceivedAt: t0, Status: "healthy", Samples: []SampleRow{
		{Metric: metrics.DiskUtilisation, ObservedAt: t0, Seq: 1, Value: 10},
		{Metric: metrics.DiskUtilisation, ObservedAt: t0, Seq: 2, Value: 20},
	}})
	if err != nil || res.Accepted != 2 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestUnknownMetricRejectedByForeignKey(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	d := mustDevice(t, s, "gamma")
	_, err := s.InsertBatch(ctx, BatchInput{DeviceID: d.ID, ReceivedAt: t0, Status: "healthy", Samples: []SampleRow{
		{Metric: "process.cmdline", ObservedAt: t0, Seq: 1, Value: 1},
	}})
	if err == nil {
		t.Fatal("unknown metric must be rejected by the database")
	}
	pts, _ := s.QueryRaw(ctx, d.ID, "process.cmdline", t0.Add(-time.Hour), t0.Add(time.Hour), 10)
	if len(pts) != 0 {
		t.Fatal("rejected batch left rows behind")
	}
}

func TestLatestValuesMarksMissingAsAbsent(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	d := mustDevice(t, s, "delta")
	if _, err := s.InsertBatch(ctx, BatchInput{DeviceID: d.ID, ReceivedAt: t0, Status: "healthy", Samples: []SampleRow{
		{Metric: metrics.CPUUtilisation, ObservedAt: t0, Seq: 1, Value: 0},
		{Metric: metrics.CPUUtilisation, ObservedAt: t0.Add(5 * time.Second), Seq: 2, Value: 12.5},
	}}); err != nil {
		t.Fatal(err)
	}
	lv, err := s.LatestValues(ctx, d.ID, metrics.Primary())
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := lv[metrics.CPUUtilisation]; !ok || v.Value != 12.5 {
		t.Fatalf("latest cpu = %+v", v)
	}
	if _, ok := lv[metrics.MemoryUtilisation]; ok {
		t.Fatal("memory has no samples and must be absent, not zero")
	}
}

func TestQueryRawEnforcesPointCap(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	d := mustDevice(t, s, "eps")
	if _, err := s.InsertBatch(ctx, BatchInput{DeviceID: d.ID, ReceivedAt: t0, Status: "healthy", Samples: cpuSamples(t0, 20, 1)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.QueryRaw(ctx, d.ID, metrics.CPUUtilisation, t0, t0.Add(time.Hour), 10); !errors.Is(err, ErrTooManyPoints) {
		t.Fatalf("err = %v, want ErrTooManyPoints", err)
	}
}

func TestRegistrationTokenIsSingleUse(t *testing.T) {
	ctx := context.Background()
	now := t0
	s := newTestStore(t, &now)
	tok := ids.NewToken(ids.RegistrationTokenPrefix)
	if err := s.CreateRegistrationToken(ctx, RegistrationToken{ID: ids.NewUUID(), TokenHash: ids.HashToken(tok), CreatedAt: t0, ExpiresAt: t0.Add(15 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	dev := Device{ID: ids.NewUUID(), Label: "first", TokenHash: ids.HashToken(ids.NewToken(ids.AgentTokenPrefix))}
	if err := s.RegisterDevice(ctx, ids.HashToken(tok), dev); err != nil {
		t.Fatal(err)
	}
	dev2 := Device{ID: ids.NewUUID(), Label: "second", TokenHash: ids.HashToken(ids.NewToken(ids.AgentTokenPrefix))}
	if err := s.RegisterDevice(ctx, ids.HashToken(tok), dev2); !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("reuse err = %v, want ErrTokenInvalid", err)
	}
	if _, err := s.GetDevice(ctx, dev2.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("second device must not exist")
	}
	toks, _ := s.ListRegistrationTokens(ctx)
	if len(toks) != 1 || toks[0].UsedAt == nil || toks[0].DeviceID == nil || *toks[0].DeviceID != dev.ID {
		t.Fatalf("token ledger = %+v", toks)
	}
}

func TestExpiredRegistrationTokenRejected(t *testing.T) {
	ctx := context.Background()
	now := t0
	s := newTestStore(t, &now)
	tok := ids.NewToken(ids.RegistrationTokenPrefix)
	_ = s.CreateRegistrationToken(ctx, RegistrationToken{ID: ids.NewUUID(), TokenHash: ids.HashToken(tok), CreatedAt: t0, ExpiresAt: t0.Add(15 * time.Minute)})
	now = t0.Add(16 * time.Minute)
	dev := Device{ID: ids.NewUUID(), Label: "late", TokenHash: "x"}
	if err := s.RegisterDevice(ctx, ids.HashToken(tok), dev); !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("err = %v, want ErrTokenInvalid", err)
	}
}

func TestDeleteDeviceCascades(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	d := mustDevice(t, s, "zeta")
	if _, err := s.InsertBatch(ctx, BatchInput{DeviceID: d.ID, ReceivedAt: t0, Status: "healthy", Samples: cpuSamples(t0, 3, 1),
		Agent: &AgentStatus{AgentVersion: "1.0.0", ReportedState: "healthy"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDevice(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = s.r.QueryRowContext(ctx, `SELECT count(*) FROM metric_sample`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d samples survived device deletion", n)
	}
	if _, err := s.GetAgentStatus(ctx, d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("agent status survived device deletion")
	}
	if err := s.DeleteDevice(ctx, d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete = %v", err)
	}
}

func TestUpdateDevicePartial(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	d := mustDevice(t, s, "eta")
	label := "eta-renamed"
	got, err := s.UpdateDevice(ctx, d.ID, DeviceUpdate{Label: &label})
	if err != nil || got.Label != label || got.SampleIntervalSec != 5 {
		t.Fatalf("got %+v err %v", got, err)
	}
	if _, err := s.UpdateDevice(ctx, ids.NewUUID(), DeviceUpdate{Label: &label}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing device update = %v", err)
	}
}
