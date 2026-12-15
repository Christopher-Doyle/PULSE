package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/ids"
)

func TestTargetCRUDAndChecks(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	d := mustDevice(t, s, "svc")
	other := mustDevice(t, s, "other")
	tg := Target{ID: ids.NewUUID(), DeviceID: d.ID, Name: "api", URL: "http://127.0.0.1:8080/healthz", Enabled: true, TimeoutMS: 2000, AllowLocal: true}
	created, err := s.UpsertTarget(ctx, tg)
	if err != nil || !created {
		t.Fatalf("create = %v, %v", created, err)
	}
	tg.Name = "api-v2"
	if created, err = s.UpsertTarget(ctx, tg); err != nil || created {
		t.Fatalf("update = %v, %v", created, err)
	}
	dup := Target{ID: ids.NewUUID(), DeviceID: d.ID, Name: "dup", URL: tg.URL, Enabled: true, TimeoutMS: 2000}
	if _, err := s.UpsertTarget(ctx, dup); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate URL = %v, want ErrConflict", err)
	}

	code := 200
	lat := int64(12)
	checks := []CheckRow{
		{ID: ids.NewUUID(), TargetID: tg.ID, ObservedAt: t0, Seq: 1, Success: true, StatusCode: &code, LatencyMS: &lat},
		{ID: ids.NewUUID(), TargetID: tg.ID, ObservedAt: t0.Add(5 * time.Second), Seq: 2, Success: false, Error: "timeout"},
		{ID: ids.NewUUID(), TargetID: tg.ID, ObservedAt: t0.Add(10 * time.Second), Seq: 3, Success: false, Error: "refused"},
	}
	res, err := s.InsertBatch(ctx, BatchInput{DeviceID: d.ID, Checks: checks, ReceivedAt: t0, Status: "healthy"})
	if err != nil || res.Accepted != 3 {
		t.Fatalf("insert checks = %+v, %v", res, err)
	}
	// Another device cannot write checks for this target.
	res, err = s.InsertBatch(ctx, BatchInput{DeviceID: other.ID, ReceivedAt: t0, Status: "healthy", Checks: []CheckRow{
		{ID: ids.NewUUID(), TargetID: tg.ID, ObservedAt: t0.Add(15 * time.Second), Seq: 4, Success: true},
	}})
	if err != nil || res.Accepted != 0 {
		t.Fatalf("foreign check accepted: %+v, %v", res, err)
	}
	got, err := s.RecentChecks(ctx, tg.ID, 10)
	if err != nil || len(got) != 3 || got[0].Error != "refused" {
		t.Fatalf("recent = %+v, %v", got, err)
	}
	sum, err := s.SummarizeChecks(ctx, tg.ID, t0.Add(time.Minute))
	if err != nil || sum.ConsecutiveFailures != 2 || sum.Total1h != 3 || sum.Success1h != 1 {
		t.Fatalf("summary = %+v, %v", sum, err)
	}
	if err := s.DeleteTarget(ctx, tg.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.RecentChecks(ctx, tg.ID, 10); len(got) != 0 {
		t.Fatal("checks survived target deletion")
	}
}

func TestMetricDefinitionsFromDatabase(t *testing.T) {
	s := newTestStore(t, nil)
	defs, err := s.MetricDefinitions(context.Background())
	if err != nil || len(defs) != 7 {
		t.Fatalf("defs = %d, %v", len(defs), err)
	}
	for _, d := range defs {
		if d.Unit == "percent" && (d.Max == nil || *d.Max != 100) {
			t.Errorf("%s: percent metric without max 100", d.Name)
		}
	}
}
