package server

import (
	"errors"
	"net/http"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/httpx"
	"github.com/Christopher-Doyle/PULSE/internal/settings"
)

func (s *Server) settingsView(r *http.Request) (api.SettingsView, error) {
	ctx := r.Context()
	v := s.d.Settings.Get()
	stor, err := s.d.Store.Storage(ctx)
	if err != nil {
		return api.SettingsView{}, err
	}
	devs, err := s.d.Store.ListDevices(ctx)
	if err != nil {
		return api.SettingsView{}, err
	}
	targets, err := s.d.Store.ListTargets(ctx, "")
	if err != nil {
		return api.SettingsView{}, err
	}
	in := settings.ProjectionInput{}
	for _, d := range devs {
		in.SampleIntervalsSec = append(in.SampleIntervalsSec, d.SampleIntervalSec)
	}
	if len(devs) > 0 {
		enabled := 0
		for _, t := range targets {
			if t.Enabled {
				enabled++
			}
		}
		in.ProbesPerDevice = (enabled + len(devs) - 1) / len(devs)
	}
	p := principal(ctx)
	rates := settings.ProjectionRates(in)
	return api.SettingsView{
		RetentionRawHours: v.RetentionRawHours, RetentionMinuteDays: v.RetentionMinuteDays, RetentionHourDays: v.RetentionHourDays,
		DiskQuotaMB: v.DiskQuotaMB, DefaultSampleIntervalSec: v.DefaultSampleIntervalSec, ReadOnly: p == nil || p.ReadOnly(),
		Storage: api.StorageView{DatabaseBytes: stor.UsedBytes, RawSamples: stor.RawSamples, Rollups: stor.Rollups,
			HealthChecks: stor.HealthChecks, ProjectedBytes: rates.Bytes(v), QuotaExceeded: s.d.Ingest.QuotaExceeded(),
			Projection: api.ProjectionRates{PerRawHour: rates.PerRawHour, PerMinuteDay: rates.PerMinuteDay, PerHourDay: rates.PerHourDay}},
	}, nil
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) error {
	v, err := s.settingsView(r)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, v)
	return nil
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) error {
	var p settings.Patch
	if err := httpx.DecodeJSON(w, r, 4<<10, &p); err != nil {
		return err
	}
	next, err := s.d.Settings.Update(r.Context(), p)
	var ve *settings.ValidationError
	if errors.As(err, &ve) {
		return httpx.Validation(ve.Fields...)
	}
	if err != nil {
		return err
	}
	s.audit(r, "settings.update", "", map[string]any{"values": next})
	v, err := s.settingsView(r)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, v)
	return nil
}

func (s *Server) purge(w http.ResponseWriter, r *http.Request) error {
	var c api.PurgeConfirm
	if err := httpx.DecodeJSON(w, r, 1<<10, &c); err != nil {
		return err
	}
	if c.Confirm != "PURGE" {
		return httpx.Validation(api.FieldError{Field: "confirm", Message: "type PURGE to confirm deleting all stored metric data"})
	}
	st, err := s.d.Store.PurgeAllMetrics(r.Context())
	if err != nil {
		return err
	}
	s.audit(r, "data.purge", "", map[string]any{"samples": st.Samples, "rollups": st.MinuteRollup, "health_checks": st.HealthChecks})
	httpx.WriteJSON(w, http.StatusOK, map[string]int64{"samples": st.Samples, "rollups": st.MinuteRollup, "health_checks": st.HealthChecks})
	return nil
}
