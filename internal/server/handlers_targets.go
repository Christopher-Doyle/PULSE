package server

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/health"
	"github.com/Christopher-Doyle/PULSE/internal/httpx"
	"github.com/Christopher-Doyle/PULSE/internal/ids"
	"github.com/Christopher-Doyle/PULSE/internal/store"
)

var errTargetNotFound = httpx.Errorf(http.StatusNotFound, api.CodeNotFound, "service target not found")

func checkView(c store.Check) *api.HealthCheckView {
	return &api.HealthCheckView{ID: c.ID, TargetID: c.TargetID, ObservedAt: c.ObservedAt.UTC(), Success: c.Success,
		StatusCode: c.StatusCode, LatencyMS: c.LatencyMS, Error: c.Error}
}

func (s *Server) targetView(ctx context.Context, t store.Target, dev store.Device) (api.ServiceTargetView, error) {
	v := api.ServiceTargetView{ID: t.ID, DeviceID: t.DeviceID, DeviceLabel: dev.Label, Name: t.Name, URL: t.URL,
		Enabled: t.Enabled, TimeoutMS: t.TimeoutMS, AllowLocal: t.AllowLocal, Synthetic: dev.Synthetic, UpdatedAt: t.UpdatedAt.UTC()}
	sum, err := s.d.Store.SummarizeChecks(ctx, t.ID, s.d.Now())
	if err != nil {
		return v, err
	}
	v.ConsecutiveFailures, v.Checks1h = sum.ConsecutiveFailures, sum.Total1h
	if sum.Total1h > 0 {
		rate := float64(sum.Success1h) / float64(sum.Total1h)
		v.SuccessRate1h = &rate
	}
	latest, err := s.d.Store.RecentChecks(ctx, t.ID, 1)
	if err != nil {
		return v, err
	}
	if len(latest) == 1 {
		v.Latest = checkView(latest[0])
	}
	return v, nil
}

// listTargets serves GET /api/v1/service-targets[?device_id=].
func (s *Server) listTargets(w http.ResponseWriter, r *http.Request) error {
	deviceID := r.URL.Query().Get("device_id")
	if deviceID != "" && !ids.IsUUID(deviceID) {
		return httpx.Validation(api.FieldError{Field: "device_id", Message: "must be a device ID"})
	}
	targets, err := s.d.Store.ListTargets(r.Context(), deviceID)
	if err != nil {
		return err
	}
	devices := map[string]store.Device{}
	out := make([]api.ServiceTargetView, 0, len(targets))
	for _, t := range targets {
		dev, ok := devices[t.DeviceID]
		if !ok {
			if dev, err = s.d.Store.GetDevice(r.Context(), t.DeviceID); err != nil {
				return err
			}
			devices[t.DeviceID] = dev
		}
		v, err := s.targetView(r.Context(), t, dev)
		if err != nil {
			return err
		}
		out = append(out, v)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"targets": out})
	return nil
}

// validateTarget checks a target and returns it in stored form; the URL is
// normalised so the same endpoint cannot be added twice under different
// spellings. Literal addresses are checked here with the same rules the
// agent applies when it dials; names are checked by the agent after
// resolution.
func validateTarget(in api.ServiceTargetInput) (store.Target, []api.FieldError) {
	var fe []api.FieldError
	t := store.Target{DeviceID: in.DeviceID, Name: strings.TrimSpace(in.Name), Enabled: true,
		TimeoutMS: api.DefaultTargetTimeoutMS, AllowLocal: in.AllowLocal}
	if !ids.IsUUID(in.DeviceID) {
		fe = append(fe, api.FieldError{Field: "device_id", Message: "must be a device ID"})
	}
	if n := utf8.RuneCountInString(t.Name); n < 1 || n > 64 {
		fe = append(fe, api.FieldError{Field: "name", Message: "must be 1 to 64 characters"})
	}
	raw := strings.TrimSpace(in.URL)
	if len(raw) > api.MaxTargetURLLength {
		fe = append(fe, api.FieldError{Field: "url", Message: "must be at most 512 characters"})
	} else if n, err := health.Normalize(raw); err != nil {
		fe = append(fe, api.FieldError{Field: "url", Message: err.Error()})
	} else {
		t.URL = n
		u, _ := health.ValidateURL(n)
		host := strings.ToLower(u.Hostname())
		if a, err := netip.ParseAddr(host); err == nil {
			switch {
			case !health.AddressAllowed(a, true):
				fe = append(fe, api.FieldError{Field: "url", Message: "points at a link-local, metadata, multicast or unspecified address, which is never probed"})
			case !health.AddressAllowed(a, in.AllowLocal):
				fe = append(fe, api.FieldError{Field: "url", Message: "is a loopback or private address; set allow_local to probe it"})
			}
		} else if (host == "localhost" || strings.HasSuffix(host, ".localhost")) && !in.AllowLocal {
			fe = append(fe, api.FieldError{Field: "url", Message: "is a loopback address; set allow_local to probe it"})
		}
	}
	if in.Enabled != nil {
		t.Enabled = *in.Enabled
	}
	if in.TimeoutMS != nil {
		t.TimeoutMS = *in.TimeoutMS
		if t.TimeoutMS < api.MinTargetTimeoutMS || t.TimeoutMS > api.MaxTargetTimeoutMS {
			fe = append(fe, api.FieldError{Field: "timeout_ms", Message: "must be between 100 and 10000"})
		}
	}
	return t, fe
}

// putTarget creates or replaces a target.
func (s *Server) putTarget(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if !ids.IsUUID(id) {
		return httpx.Validation(api.FieldError{Field: "id", Message: "must be a UUID"})
	}
	var in api.ServiceTargetInput
	if err := httpx.DecodeJSON(w, r, 4<<10, &in); err != nil {
		return err
	}
	t, fe := validateTarget(in)
	if len(fe) > 0 {
		return httpx.Validation(fe...)
	}
	t.ID = id
	dev, err := s.d.Store.GetDevice(r.Context(), t.DeviceID)
	if errors.Is(err, store.ErrNotFound) {
		return httpx.Validation(api.FieldError{Field: "device_id", Message: "no such device"})
	}
	if err != nil {
		return err
	}
	if prev, err := s.d.Store.GetTarget(r.Context(), id); err == nil && prev.DeviceID != t.DeviceID {
		// Moving a target would attach its history to another device.
		return httpx.Validation(api.FieldError{Field: "device_id", Message: "cannot be changed; delete the target and add it to the other device"})
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	created, err := s.d.Store.UpsertTarget(r.Context(), t)
	if errors.Is(err, store.ErrConflict) {
		return httpx.Errorf(http.StatusConflict, api.CodeConflict, "this device already checks that URL")
	}
	if err != nil {
		return err
	}
	stored, err := s.d.Store.GetTarget(r.Context(), id)
	if err != nil {
		return err
	}
	v, err := s.targetView(r.Context(), stored, dev)
	if err != nil {
		return err
	}
	action, status := "service_target.update", http.StatusOK
	if created {
		action, status = "service_target.create", http.StatusCreated
	}
	s.audit(r, action, id, map[string]any{"device_id": t.DeviceID, "url": t.URL, "enabled": t.Enabled, "allow_local": t.AllowLocal})
	httpx.WriteJSON(w, status, v)
	return nil
}

func (s *Server) deleteTarget(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if !ids.IsUUID(id) {
		return errTargetNotFound
	}
	err := s.d.Store.DeleteTarget(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		return errTargetNotFound
	}
	if err != nil {
		return err
	}
	s.audit(r, "service_target.delete", id, nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// listChecks serves GET /api/v1/service-targets/{id}/checks?limit=.
func (s *Server) listChecks(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if !ids.IsUUID(id) {
		return errTargetNotFound
	}
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 500 {
			return httpx.Validation(api.FieldError{Field: "limit", Message: "must be between 1 and 500"})
		}
		limit = n
	}
	if _, err := s.d.Store.GetTarget(r.Context(), id); errors.Is(err, store.ErrNotFound) {
		return errTargetNotFound
	} else if err != nil {
		return err
	}
	checks, err := s.d.Store.RecentChecks(r.Context(), id, limit)
	if err != nil {
		return err
	}
	out := make([]*api.HealthCheckView, len(checks))
	for i, c := range checks {
		out[i] = checkView(c)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"checks": out})
	return nil
}
