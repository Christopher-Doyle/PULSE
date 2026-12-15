package stream

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/liveness"
	"github.com/Christopher-Doyle/PULSE/internal/store"
)

// SamplePoint is one sample in a samples event.
type SamplePoint struct {
	Metric string    `json:"metric"`
	T      time.Time `json:"t"`
	V      float64   `json:"v"`
}

// SamplesPayload is the payload of a samples event.
type SamplesPayload struct {
	DeviceID  string        `json:"device_id"`
	Synthetic bool          `json:"synthetic"`
	Samples   []SamplePoint `json:"samples"`
}

// StatusPayload is the payload of a device.status event.
type StatusPayload struct {
	DeviceID  string `json:"device_id"`
	From      string `json:"from,omitempty"`
	To        string `json:"to"`
	Synthetic bool   `json:"synthetic"`
}

// CheckPayload is the payload of a health.check event.
type CheckPayload struct {
	DeviceID   string    `json:"device_id"`
	TargetID   string    `json:"target_id"`
	ObservedAt time.Time `json:"observed_at"`
	Success    bool      `json:"success"`
	StatusCode *int      `json:"status_code,omitempty"`
	LatencyMS  *int64    `json:"latency_ms,omitempty"`
	Error      string    `json:"error,omitempty"`
	Synthetic  bool      `json:"synthetic"`
}

// StatusListener is told about effective status transitions (alerts).
type StatusListener func(ctx context.Context, dev store.Device, from, to string)

// Tracker owns each device's effective status (stored status adjusted for
// heartbeat age), publishes stored data to the hub, and sweeps for devices
// that have gone silent. It implements ingest.Observer.
type Tracker struct {
	hub      *Hub
	st       *store.Store
	now      func() time.Time
	log      *slog.Logger
	interval time.Duration

	mu        sync.Mutex
	status    map[string]string
	listeners []StatusListener
}

// NewTracker builds a tracker; interval is the offline sweep period (default 5 s).
func NewTracker(hub *Hub, st *store.Store, now func() time.Time, log *slog.Logger, interval time.Duration) *Tracker {
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	if interval <= 0 {
		interval = 5 * time.Second
	}
	return &Tracker{hub: hub, st: st, now: now, log: log, interval: interval, status: map[string]string{}}
}

// OnStatus registers a transition listener.
func (t *Tracker) OnStatus(l StatusListener) {
	t.mu.Lock()
	t.listeners = append(t.listeners, l)
	t.mu.Unlock()
}

// BatchStored publishes a stored batch and the reporting device's status.
func (t *Tracker) BatchStored(ctx context.Context, dev store.Device, res store.BatchResult, _, newStatus string) {
	if len(res.NewSamples) > 0 {
		p := SamplesPayload{DeviceID: dev.ID, Synthetic: dev.Synthetic, Samples: make([]SamplePoint, len(res.NewSamples))}
		for i, s := range res.NewSamples {
			p.Samples[i] = SamplePoint{Metric: s.Metric, T: s.ObservedAt.UTC(), V: s.Value}
		}
		t.hub.Publish(api.EventSamples, dev.ID, p)
	}
	for _, c := range res.NewChecks {
		t.hub.Publish(api.EventHealthCheck, c.TargetID, CheckPayload{
			DeviceID: dev.ID, TargetID: c.TargetID, ObservedAt: c.ObservedAt.UTC(), Success: c.Success,
			StatusCode: c.StatusCode, LatencyMS: c.LatencyMS, Error: c.Error, Synthetic: dev.Synthetic,
		})
	}
	// The device has just reported, so its stored status is its effective one.
	t.transition(ctx, dev, newStatus)
}

func (t *Tracker) transition(ctx context.Context, dev store.Device, to string) {
	t.mu.Lock()
	from, known := t.status[dev.ID]
	t.status[dev.ID] = to
	listeners := t.listeners
	t.mu.Unlock()
	if known && from == to {
		return
	}
	t.hub.Publish(api.EventDeviceStatus, dev.ID, StatusPayload{DeviceID: dev.ID, From: from, To: to, Synthetic: dev.Synthetic})
	if known {
		for _, l := range listeners {
			l(ctx, dev, from, to)
		}
	}
}

// Sweep recomputes every device's effective status and forgets deleted ones.
func (t *Tracker) Sweep(ctx context.Context) error {
	devs, err := t.st.ListDevices(ctx)
	if err != nil {
		return err
	}
	now := t.now()
	seen := make(map[string]bool, len(devs))
	for _, d := range devs {
		seen[d.ID] = true
		t.transition(ctx, d, liveness.Effective(d.Status, d.LastSeen, now, time.Duration(d.SampleIntervalSec)*time.Second))
	}
	t.mu.Lock()
	for id := range t.status {
		if !seen[id] {
			delete(t.status, id)
		}
	}
	t.mu.Unlock()
	return nil
}

// Run sweeps until ctx ends.
func (t *Tracker) Run(ctx context.Context) {
	tick := time.NewTicker(t.interval)
	defer tick.Stop()
	for {
		if err := t.Sweep(ctx); err != nil && ctx.Err() == nil {
			t.log.Error("liveness sweep failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
