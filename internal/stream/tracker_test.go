package stream

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/ids"
	"github.com/Christopher-Doyle/PULSE/internal/metrics"
	"github.com/Christopher-Doyle/PULSE/internal/store"
	"github.com/Christopher-Doyle/PULSE/internal/testutil"
)

func TestTrackerPublishesBatchesAndOfflineTransitions(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	st, err := store.Open(filepath.Join(testutil.TempDir(t), "t.db"), store.Options{Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	dev := store.Device{ID: ids.NewUUID(), Label: "box", TokenHash: ids.HashToken(ids.NewToken(ids.AgentTokenPrefix)), SampleIntervalSec: 5}
	if err := st.CreateDevice(ctx, dev); err != nil {
		t.Fatal(err)
	}
	hub := New(Options{Now: clock, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	tr := NewTracker(hub, st, clock, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Second)
	var transitions []string
	tr.OnStatus(func(_ context.Context, _ store.Device, from, to string) {
		transitions = append(transitions, from+">"+to)
	})

	res, err := st.InsertBatch(ctx, store.BatchInput{
		DeviceID: dev.ID, BatchID: ids.NewUUID(), ReceivedAt: now, Status: api.StatusHealthy,
		Samples: []store.SampleRow{{Metric: metrics.CPUUtilisation, ObservedAt: now, Seq: 1, Value: 12.5}},
	})
	if err != nil {
		t.Fatal(err)
	}
	tr.BatchStored(ctx, dev, res, api.StatusHealthy, api.StatusHealthy)
	if len(hub.ring) != 2 || hub.ring[0].Type != api.EventSamples || hub.ring[1].Type != api.EventDeviceStatus {
		t.Fatalf("events = %+v", hub.ring)
	}
	if p := hub.ring[0].Payload.(SamplesPayload); len(p.Samples) != 1 || p.Samples[0].V != 12.5 {
		t.Fatalf("samples payload = %+v", p)
	}

	// Still fresh: the sweep changes nothing.
	if err := tr.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if len(hub.ring) != 2 {
		t.Fatalf("unexpected events: %+v", hub.ring[2:])
	}
	// Silent past the liveness window: offline, published once.
	now = now.Add(time.Minute)
	_ = tr.Sweep(ctx)
	_ = tr.Sweep(ctx)
	if len(hub.ring) != 3 {
		t.Fatalf("events = %+v", hub.ring)
	}
	if p := hub.ring[2].Payload.(StatusPayload); p.From != api.StatusHealthy || p.To != api.StatusOffline {
		t.Fatalf("status payload = %+v", p)
	}
	if len(transitions) != 1 || transitions[0] != "healthy>offline" {
		t.Fatalf("transitions = %v", transitions)
	}
}
