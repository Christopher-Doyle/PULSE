package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/httpx"
	"github.com/Christopher-Doyle/PULSE/internal/ids"
	"github.com/Christopher-Doyle/PULSE/internal/store"
)

var alertStates = map[string]bool{api.AlertPending: true, api.AlertFiring: true, api.AlertRecovering: true, api.AlertResolved: true}

// listAlerts serves GET /api/v1/alerts?state=firing,recovering&device_id=&limit=.
func (s *Server) listAlerts(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	var f store.AlertFilter
	var fe []api.FieldError
	if raw := q.Get("state"); raw != "" {
		for _, st := range strings.Split(raw, ",") {
			if st == "active" {
				f.States = append(f.States, api.AlertFiring, api.AlertRecovering)
				continue
			}
			if !alertStates[st] {
				fe = append(fe, api.FieldError{Field: "state", Message: "must be active, pending, firing, recovering or resolved"})
				break
			}
			f.States = append(f.States, st)
		}
	}
	if id := q.Get("device_id"); id != "" {
		if !ids.IsUUID(id) {
			fe = append(fe, api.FieldError{Field: "device_id", Message: "must be a device ID"})
		}
		f.DeviceID = id
	}
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 500 {
			fe = append(fe, api.FieldError{Field: "limit", Message: "must be between 1 and 500"})
		}
		f.Limit = n
	}
	if len(fe) > 0 {
		return httpx.Validation(fe...)
	}
	out, err := s.d.Alerts.List(r.Context(), f)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"alerts": out})
	return nil
}

func (s *Server) getAlert(w http.ResponseWriter, r *http.Request) error {
	d, err := s.d.Alerts.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, d)
	return nil
}

// ackAlert records an acknowledgement. It changes alert metadata only.
func (s *Server) ackAlert(w http.ResponseWriter, r *http.Request) error {
	p := principal(r.Context())
	v, err := s.d.Alerts.Acknowledge(r.Context(), r.PathValue("id"), p.Username)
	if err != nil {
		return err
	}
	s.audit(r, "alert.acknowledge", v.ID, nil)
	httpx.WriteJSON(w, http.StatusOK, v)
	return nil
}

func (s *Server) listAlertRules(w http.ResponseWriter, r *http.Request) error {
	rules, err := s.d.Alerts.Rules(r.Context())
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"rules": rules})
	return nil
}

// putAlertRule creates (version 0) or replaces (current version) a rule.
func (s *Server) putAlertRule(w http.ResponseWriter, r *http.Request) error {
	var in api.AlertRuleInput
	if err := httpx.DecodeJSON(w, r, 4<<10, &in); err != nil {
		return err
	}
	v, created, err := s.d.Alerts.PutRule(r.Context(), r.PathValue("id"), in)
	if err != nil {
		return err
	}
	action := "alert_rule.update"
	status := http.StatusOK
	if created {
		action, status = "alert_rule.create", http.StatusCreated
	}
	s.audit(r, action, v.ID, map[string]any{"metric": v.Metric, "sentence": v.Sentence})
	httpx.WriteJSON(w, status, v)
	return nil
}

func (s *Server) deleteAlertRule(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if err := s.d.Alerts.DeleteRule(r.Context(), id); err != nil {
		return err
	}
	s.audit(r, "alert_rule.delete", id, nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}
