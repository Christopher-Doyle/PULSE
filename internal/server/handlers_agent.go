package server

import (
	"errors"
	"net/http"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/httpx"
	"github.com/Christopher-Doyle/PULSE/internal/ids"
	"github.com/Christopher-Doyle/PULSE/internal/store"
)

const rollupStaleAfter = 5 * time.Minute

func fromUnixMS(v int64) time.Time { return time.UnixMilli(v).UTC() }

func (s *Server) ingest(w http.ResponseWriter, r *http.Request) error {
	dev, err := s.d.Ingest.Authenticate(r.Context(), r.Header.Get("Authorization"))
	if err != nil {
		return err
	}
	var b api.IngestBatch
	if err := httpx.DecodeJSON(w, r, api.MaxIngestBodyBytes, &b); err != nil {
		return err
	}
	res, err := s.d.Ingest.Ingest(r.Context(), dev, b)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusAccepted, res)
	return nil
}

func (s *Server) agentConfig(w http.ResponseWriter, r *http.Request) error {
	dev, err := s.d.Ingest.Authenticate(r.Context(), r.Header.Get("Authorization"))
	if err != nil {
		return err
	}
	cfg, err := s.d.Ingest.AgentConfig(r.Context(), dev)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, cfg)
	return nil
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) error {
	if s.d.Demo {
		return httpx.Errorf(http.StatusForbidden, api.CodeReadOnlyDemo, "the synthetic demo does not accept agents")
	}
	var req api.RegisterRequest
	if err := httpx.DecodeJSON(w, r, 4<<10, &req); err != nil {
		return err
	}
	resp, err := s.d.Ingest.Register(r.Context(), httpx.ClientIP(r), req)
	if err != nil {
		return err
	}
	s.audit(r, "device.register", resp.DeviceID, map[string]any{"label": req.Label, "rotated": req.ReplaceDeviceID != ""})
	httpx.WriteJSON(w, http.StatusCreated, resp)
	return nil
}

func (s *Server) createRegistrationToken(w http.ResponseWriter, r *http.Request) error {
	var req api.RegistrationTokenRequest
	if err := httpx.DecodeOptionalJSON(w, r, 1<<10, &req); err != nil {
		return err
	}
	if req.DeviceID != "" {
		if !ids.IsUUID(req.DeviceID) {
			return httpx.Validation(api.FieldError{Field: "device_id", Message: "must be a device UUID"})
		}
		d, err := s.d.Store.GetDevice(r.Context(), req.DeviceID)
		if errors.Is(err, store.ErrNotFound) {
			return httpx.Errorf(http.StatusNotFound, api.CodeNotFound, "no such device")
		}
		if err != nil {
			return err
		}
		if d.Synthetic {
			return httpx.Validation(api.FieldError{Field: "device_id", Message: "is a synthetic demo device"})
		}
	}
	tok, rec, err := s.d.Ingest.NewRegistrationToken(r.Context(), req.DeviceID)
	if err != nil {
		return err
	}
	s.audit(r, "registration_token.create", rec.ID, map[string]any{"for_device_id": req.DeviceID})
	httpx.WriteJSON(w, http.StatusCreated, api.RegistrationTokenView{ID: rec.ID, Token: tok, CreatedAt: rec.CreatedAt,
		ExpiresAt: rec.ExpiresAt, ForDeviceID: rec.ForDeviceID})
	return nil
}

func (s *Server) listRegistrationTokens(w http.ResponseWriter, r *http.Request) error {
	toks, err := s.d.Store.ListRegistrationTokens(r.Context())
	if err != nil {
		return err
	}
	out := make([]api.RegistrationTokenView, 0, len(toks))
	for _, t := range toks {
		out = append(out, api.RegistrationTokenView{ID: t.ID, CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt, UsedAt: t.UsedAt,
			DeviceID: t.DeviceID, ForDeviceID: t.ForDeviceID})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"tokens": out})
	return nil
}
