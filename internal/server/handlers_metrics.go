package server

import (
	"errors"
	"net/http"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/httpx"
	"github.com/Christopher-Doyle/PULSE/internal/ids"
	"github.com/Christopher-Doyle/PULSE/internal/metrics"
	"github.com/Christopher-Doyle/PULSE/internal/series"
	"github.com/Christopher-Doyle/PULSE/internal/store"
)

// maxPoints caps any single series response.
const maxPoints = 20000

// maxRange is the longest window each resolution may query.
var maxRange = map[string]time.Duration{
	api.ResolutionRaw:    24 * time.Hour,
	api.ResolutionMinute: 7 * 24 * time.Hour,
	api.ResolutionHour:   30 * 24 * time.Hour,
}

func (s *Server) metricDefinitions(w http.ResponseWriter, r *http.Request) error {
	defs, err := s.d.Store.MetricDefinitions(r.Context())
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"definitions": defs})
	return nil
}

// seriesQuery is a validated query.
type seriesQuery struct {
	dev        store.Device
	def        metrics.Definition
	from, to   time.Time
	resolution string
}

func (s *Server) parseSeriesQuery(r *http.Request) (seriesQuery, error) {
	var q seriesQuery
	v := r.URL.Query()
	var f []api.FieldError
	devID := v.Get("device_id")
	if !ids.IsUUID(devID) {
		f = append(f, api.FieldError{Field: "device_id", Message: "must be a device UUID"})
	}
	defs, err := s.d.Store.MetricDefinitions(r.Context())
	if err != nil {
		return q, err
	}
	found := false
	for _, d := range defs {
		if d.Name == v.Get("metric") {
			q.def, found = d, true
		}
	}
	if !found {
		f = append(f, api.FieldError{Field: "metric", Message: "must be a defined metric"})
	}
	parse := func(field string) time.Time {
		t, err := time.Parse(time.RFC3339, v.Get(field))
		if err != nil {
			f = append(f, api.FieldError{Field: field, Message: "must be an RFC 3339 timestamp"})
		}
		return t.UTC()
	}
	q.from, q.to = parse("from"), parse("to")
	q.resolution = v.Get("resolution")
	limit, ok := maxRange[q.resolution]
	if !ok {
		f = append(f, api.FieldError{Field: "resolution", Message: "must be raw, 1m or 1h"})
	}
	if !q.from.IsZero() && !q.to.IsZero() {
		if !q.to.After(q.from) {
			f = append(f, api.FieldError{Field: "to", Message: "must be after from"})
		} else if ok && q.to.Sub(q.from) > limit {
			f = append(f, api.FieldError{Field: "to", Message: "range is too long for " + q.resolution + " resolution (max " + limit.String() + ")"})
		}
	}
	if len(f) > 0 {
		return q, httpx.Validation(f...)
	}
	q.dev, err = s.d.Store.GetDevice(r.Context(), devID)
	if errors.Is(err, store.ErrNotFound) {
		return q, errDeviceNotFound
	}
	return q, err
}

func (s *Server) loadSeries(r *http.Request, q seriesQuery) (api.Series, error) {
	ctx := r.Context()
	now := s.d.Now()
	out := api.Series{DeviceID: q.dev.ID, Metric: q.def.Name, Unit: q.def.Unit, Resolution: q.resolution,
		From: q.from, To: q.to, Synthetic: q.dev.Synthetic, Points: []api.Point{}, Gaps: []api.Interval{}, Annotations: []api.Annotation{}}
	var pts []store.Point
	var err error
	var continuity, lag time.Duration
	switch q.resolution {
	case api.ResolutionRaw:
		pts, err = s.d.Store.QueryRaw(ctx, q.dev.ID, q.def.Name, q.from, q.to, maxPoints)
		continuity = series.RawContinuity(time.Duration(q.dev.SampleIntervalSec) * time.Second)
		out.BucketSec = q.dev.SampleIntervalSec
	case api.ResolutionMinute:
		pts, err = s.d.Store.QueryRollup(ctx, q.dev.ID, q.def.Name, store.BucketMinute, q.from, q.to, maxPoints)
		continuity, lag, out.BucketSec = time.Minute, 2*time.Minute, store.BucketMinute
	case api.ResolutionHour:
		pts, err = s.d.Store.QueryRollup(ctx, q.dev.ID, q.def.Name, store.BucketHour, q.from, q.to, maxPoints)
		continuity, out.BucketSec = time.Hour, store.BucketHour
	}
	if errors.Is(err, store.ErrTooManyPoints) {
		return out, httpx.Errorf(http.StatusUnprocessableEntity, api.CodeUnprocessable, "too many points; choose a coarser resolution or a shorter range")
	}
	if err != nil {
		return out, err
	}
	ts := make([]time.Time, len(pts))
	for i, p := range pts {
		ts[i] = p.T
		out.Points = append(out.Points, api.Point{T: p.T, Avg: p.Avg, Min: p.Min, Max: p.Max, Count: p.Count})
	}
	// The future is not a gap, and the newest buckets may still be rolling up.
	end := q.to
	if lim := now.Add(-lag); end.After(lim) {
		end = lim
	}
	for _, g := range series.Gaps(ts, q.from, end, continuity) {
		out.Gaps = append(out.Gaps, api.Interval{From: g.From, To: g.To})
	}
	// CPU percent needs two counter readings, so the first interval after
	// an agent starts has no value. Mark it so charts can explain the gap.
	if q.def.Name == metrics.CPUUtilisation {
		if a, err := s.d.Store.GetAgentStatus(ctx, q.dev.ID); err == nil && a.StartedAt != nil &&
			!a.StartedAt.Before(q.from) && a.StartedAt.Before(q.to) {
			warmEnd, err := s.d.Store.FirstSampleAfter(ctx, q.dev.ID, metrics.CPUUtilisation, *a.StartedAt)
			if err != nil {
				warmEnd = now
			}
			out.Annotations = append(out.Annotations, api.Annotation{Kind: "warmup", From: *a.StartedAt, To: warmEnd})
		}
	}
	return out, nil
}

func (s *Server) queryMetrics(w http.ResponseWriter, r *http.Request) error {
	q, err := s.parseSeriesQuery(r)
	if err != nil {
		return err
	}
	out, err := s.loadSeries(r, q)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}
