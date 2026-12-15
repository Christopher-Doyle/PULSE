package server

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/httpx"
	"github.com/Christopher-Doyle/PULSE/internal/ids"
	"github.com/Christopher-Doyle/PULSE/internal/liveness"
	"github.com/Christopher-Doyle/PULSE/internal/metrics"
	"github.com/Christopher-Doyle/PULSE/internal/store"
)

var errDeviceNotFound = httpx.Errorf(http.StatusNotFound, api.CodeNotFound, "device not found")

func (s *Server) unitOf(name string) string {
	for _, d := range metrics.Builtin() {
		if d.Name == name {
			return d.Unit
		}
	}
	return ""
}

// deviceView assembles the dashboard summary for one device.
func (s *Server) deviceView(ctx context.Context, d store.Device, now time.Time, active map[string]int) (api.DeviceView, error) {
	period := time.Duration(d.SampleIntervalSec) * time.Second
	v := api.DeviceView{
		ID: d.ID, Label: d.Label, Platform: d.Platform, LastSeen: d.LastSeen, SampleIntervalSec: d.SampleIntervalSec,
		Synthetic: d.Synthetic, CreatedAt: d.CreatedAt, ActiveAlerts: active[d.ID],
		Status:            liveness.Effective(d.Status, d.LastSeen, now, period),
		LivenessWindowSec: int(liveness.Window(period).Seconds()),
		Latest:            map[string]api.LatestValue{},
	}
	if age := liveness.HeartbeatAge(d.LastSeen, now); age != nil {
		sec := math.Round(age.Seconds()*10) / 10
		v.HeartbeatAgeSec = &sec
	}
	names := make([]string, 0, 7)
	for _, def := range metrics.Builtin() {
		names = append(names, def.Name)
	}
	latest, err := s.d.Store.LatestValues(ctx, d.ID, names)
	if err != nil {
		return v, err
	}
	for name, lv := range latest {
		v.Latest[name] = api.LatestValue{Value: lv.Value, Unit: s.unitOf(name), ObservedAt: lv.ObservedAt}
	}
	if a, err := s.d.Store.GetAgentStatus(ctx, d.ID); err == nil {
		v.Agent = &api.AgentView{Version: a.AgentVersion, State: a.ReportedState, BufferDepth: a.BufferDepth,
			DroppedSamples: a.DroppedSamples, SendErrors: a.SendErrors, StartedAt: a.StartedAt, UpdatedAt: a.UpdatedAt}
	} else if !errors.Is(err, store.ErrNotFound) {
		return v, err
	}
	// Uptime: share of minutes with data over the last 24 h, counted only
	// since the device was registered. Unknown (nil) before a full minute.
	from := now.Add(-24 * time.Hour)
	if d.CreatedAt.After(from) {
		from = d.CreatedAt
	}
	if total := now.Sub(from).Minutes(); total >= 1 {
		up, err := s.d.Store.UptimeMinutes(ctx, d.ID, metrics.MemoryUtilisation, from, now)
		if err != nil {
			return v, err
		}
		pct := float64(up) / total * 100
		if pct > 100 {
			pct = 100
		}
		v.Uptime24hPct = &pct
	}
	return v, nil
}

func (s *Server) activeCounts(ctx context.Context) (map[string]int, error) {
	if s.d.Alerts == nil {
		return map[string]int{}, nil
	}
	return s.d.Alerts.ActiveCounts(ctx)
}

func (s *Server) deviceViews(ctx context.Context) ([]api.DeviceView, error) {
	devs, err := s.d.Store.ListDevices(ctx)
	if err != nil {
		return nil, err
	}
	active, err := s.activeCounts(ctx)
	if err != nil {
		return nil, err
	}
	now := s.d.Now()
	out := make([]api.DeviceView, 0, len(devs))
	for _, d := range devs {
		v, err := s.deviceView(ctx, d, now, active)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) error {
	views, err := s.deviceViews(r.Context())
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"devices": views, "generated_at": s.d.Now().UTC()})
	return nil
}

func (s *Server) loadDevice(r *http.Request) (store.Device, error) {
	id := r.PathValue("id")
	if !ids.IsUUID(id) {
		return store.Device{}, errDeviceNotFound
	}
	d, err := s.d.Store.GetDevice(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		return d, errDeviceNotFound
	}
	return d, err
}

func (s *Server) getDevice(w http.ResponseWriter, r *http.Request) error {
	d, err := s.loadDevice(r)
	if err != nil {
		return err
	}
	active, err := s.activeCounts(r.Context())
	if err != nil {
		return err
	}
	v, err := s.deviceView(r.Context(), d, s.d.Now(), active)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, v)
	return nil
}

// validLabel accepts 1–64 printable characters without leading/trailing space.
func validLabel(l string) bool {
	if l == "" || l != strings.TrimSpace(l) || !utf8.ValidString(l) || utf8.RuneCountInString(l) > 64 {
		return false
	}
	for _, r := range l {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

func (s *Server) patchDevice(w http.ResponseWriter, r *http.Request) error {
	d, err := s.loadDevice(r)
	if err != nil {
		return err
	}
	var p api.DevicePatch
	if err := httpx.DecodeJSON(w, r, 4<<10, &p); err != nil {
		return err
	}
	var f []api.FieldError
	if p.Label != nil && !validLabel(*p.Label) {
		f = append(f, api.FieldError{Field: "label", Message: "must be 1 to 64 printable characters without surrounding spaces"})
	}
	if p.SampleIntervalSec != nil && (*p.SampleIntervalSec < 1 || *p.SampleIntervalSec > 60) {
		f = append(f, api.FieldError{Field: "sample_interval_sec", Message: "must be between 1 and 60"})
	}
	if len(f) > 0 {
		return httpx.Validation(f...)
	}
	upd, err := s.d.Store.UpdateDevice(r.Context(), d.ID, store.DeviceUpdate{Label: p.Label, SampleIntervalSec: p.SampleIntervalSec})
	if err != nil {
		return err
	}
	s.audit(r, "device.update", d.ID, map[string]any{"label": upd.Label, "sample_interval_sec": upd.SampleIntervalSec})
	active, err := s.activeCounts(r.Context())
	if err != nil {
		return err
	}
	v, err := s.deviceView(r.Context(), upd, s.d.Now(), active)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, v)
	return nil
}

func (s *Server) deleteDevice(w http.ResponseWriter, r *http.Request) error {
	d, err := s.loadDevice(r)
	if err != nil {
		return err
	}
	var c api.DeleteConfirm
	if err := httpx.DecodeJSON(w, r, 1<<10, &c); err != nil {
		return err
	}
	if c.ConfirmLabel != d.Label {
		return httpx.Validation(api.FieldError{Field: "confirm_label", Message: "type the device label exactly to confirm deletion"})
	}
	if err := s.d.Store.DeleteDevice(r.Context(), d.ID); err != nil {
		return err
	}
	s.audit(r, "device.delete", d.ID, map[string]any{"label": d.Label})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) error {
	// Read the stream cursor first: any event after it will be replayed, so
	// the snapshot plus the stream never miss an update.
	cursor := ""
	if s.d.Live != nil {
		cursor = s.d.Live.Cursor()
	}
	views, err := s.deviceViews(r.Context())
	if err != nil {
		return err
	}
	active := []api.AlertView{}
	if s.d.Alerts != nil {
		if active, err = s.d.Alerts.Active(r.Context()); err != nil {
			return err
		}
	}
	spark, err := s.sparklines(r.Context(), views, s.d.Now())
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"devices": views, "active_alerts": active, "stream_cursor": cursor, "sparklines": spark,
		"synthetic": s.d.Demo, "generated_at": s.d.Now().UTC(),
	})
	return nil
}

// Sparkline shape: the last sparkWindow of each primary metric, averaged
// into sparkBucket buckets (at most 60 points). Empty buckets are left out
// so the client draws them as gaps.
const (
	sparkWindow = 10 * time.Minute
	sparkBucket = 10 * time.Second
	sparkLimit  = 5000
)

// sparklines returns device -> metric -> [[unix ms, value], ...].
func (s *Server) sparklines(ctx context.Context, views []api.DeviceView, now time.Time) (map[string]map[string][][2]float64, error) {
	out := make(map[string]map[string][][2]float64, len(views))
	from := now.Add(-sparkWindow).Truncate(sparkBucket)
	for _, v := range views {
		per := map[string][][2]float64{}
		for _, m := range metrics.Primary() {
			pts, err := s.d.Store.QueryRaw(ctx, v.ID, m, from, now, sparkLimit)
			if errors.Is(err, store.ErrTooManyPoints) {
				continue
			}
			if err != nil {
				return nil, err
			}
			series := [][2]float64{}
			var bucket time.Time
			var sum float64
			var n int
			flush := func() {
				if n > 0 {
					series = append(series, [2]float64{float64(bucket.UnixMilli()), math.Round(sum/float64(n)*100) / 100})
				}
			}
			for _, p := range pts {
				b := p.T.Truncate(sparkBucket)
				if !b.Equal(bucket) {
					flush()
					bucket, sum, n = b, 0, 0
				}
				sum += p.Avg
				n++
			}
			flush()
			per[m] = series
		}
		out[v.ID] = per
	}
	return out, nil
}
