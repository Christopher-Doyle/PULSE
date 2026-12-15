package server

import (
	"net/http"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/httpx"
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
	tok, rec, err := s.d.Ingest.NewRegistrationToken(r.Context())
	if err != nil {
		return err
	}
	s.audit(r, "registration_token.create", rec.ID, nil)
	httpx.WriteJSON(w, http.StatusCreated, api.RegistrationTokenView{ID: rec.ID, Token: tok, CreatedAt: rec.CreatedAt, ExpiresAt: rec.ExpiresAt})
	return nil
}

func (s *Server) listRegistrationTokens(w http.ResponseWriter, r *http.Request) error {
	toks, err := s.d.Store.ListRegistrationTokens(r.Context())
	if err != nil {
		return err
	}
	out := make([]api.RegistrationTokenView, 0, len(toks))
	for _, t := range toks {
		out = append(out, api.RegistrationTokenView{ID: t.ID, CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt, UsedAt: t.UsedAt, DeviceID: t.DeviceID})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"tokens": out})
	return nil
}
