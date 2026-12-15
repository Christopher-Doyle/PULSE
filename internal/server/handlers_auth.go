package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/auth"
	"github.com/Christopher-Doyle/PULSE/internal/httpx"
	"github.com/Christopher-Doyle/PULSE/internal/ratelimit"
	"github.com/Christopher-Doyle/PULSE/internal/version"
)

const maxAuthBody = 4 << 10

func (s *Server) health(w http.ResponseWriter, _ *http.Request) error {
	v := version.Get()
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": v.Version, "commit": v.Commit})
	return nil
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) error {
	v := version.Get()
	checks := map[string]any{}
	ok := true
	if err := s.d.Store.Ping(r.Context()); err != nil {
		checks["database"], ok = "unavailable", false
	} else if err := s.d.Store.CheckSchema(r.Context()); err != nil {
		checks["database"], ok = "migrations pending", false
	} else {
		checks["database"] = "ok"
	}
	last := s.lastRollup.Load()
	switch {
	case s.workerErr.Load().(string) != "":
		checks["rollup_worker"], ok = "failing", false
	case last == 0:
		checks["rollup_worker"] = "starting"
		checks["last_rollup_at"] = nil
	default:
		at := fromUnixMS(last)
		checks["last_rollup_at"] = at
		if s.d.Now().Sub(at) > rollupStaleAfter {
			checks["rollup_worker"], ok = "stalled", false
		} else {
			checks["rollup_worker"] = "ok"
		}
	}
	if s.d.Live != nil {
		checks["stream_clients"] = s.d.Live.Clients()
		checks["stream_queue_depth"] = s.d.Live.QueueDepth()
	}
	checks["storage_quota"] = "ok"
	if s.d.Ingest.QuotaExceeded() {
		checks["storage_quota"] = "exceeded"
	}
	status, code := "ready", http.StatusOK
	if !ok {
		status, code = "not_ready", http.StatusServiceUnavailable
	}
	httpx.WriteJSON(w, code, map[string]any{"status": status, "version": v.Version, "commit": v.Commit, "checks": checks})
	return nil
}

func (s *Server) sessionState(w http.ResponseWriter, r *http.Request) error {
	p, err := s.d.Auth.Resolve(r.Context(), r)
	if err != nil {
		return err
	}
	if p == nil && s.d.Demo {
		var ra *auth.LoginRetryAfter
		p, err = s.d.Auth.StartDemo(r.Context(), w, httpx.ClientIP(r))
		if errors.As(err, &ra) {
			return &httpx.Error{Status: http.StatusTooManyRequests, Code: api.CodeRateLimited,
				Message: "too many new demo sessions from this address; wait before trying again", RetryAfter: ratelimit.RetrySeconds(ra.Wait)}
		}
		if err != nil {
			return err
		}
	}
	if p != nil {
		httpx.WriteJSON(w, http.StatusOK, stateOf(p, s.d.Demo))
		return nil
	}
	need, err := s.d.Auth.NeedsSetup(r.Context())
	if err != nil {
		return err
	}
	st := auth.StateSignedOut
	if need {
		st = auth.StateSetupRequired
	}
	httpx.WriteJSON(w, http.StatusOK, api.SessionState{State: st, Demo: s.d.Demo})
	return nil
}

func stateOf(p *auth.Principal, demo bool) api.SessionState {
	st := auth.StateOwner
	if p.Kind == auth.KindDemo {
		st = auth.StateDemo
	}
	return api.SessionState{State: st, Username: p.Username, CSRFToken: p.CSRF, ReadOnly: p.ReadOnly(), Demo: demo}
}

func credentialErrors(c api.Credentials) []api.FieldError {
	var f []api.FieldError
	if m := auth.ValidateUsername(c.Username); m != "" {
		f = append(f, api.FieldError{Field: "username", Message: m})
	}
	if m := auth.ValidatePassword(c.Password); m != "" {
		f = append(f, api.FieldError{Field: "password", Message: m})
	}
	return f
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) error {
	if s.d.Demo {
		return httpx.Errorf(http.StatusForbidden, api.CodeReadOnlyDemo, "the synthetic demo has no owner account")
	}
	var c api.SetupRequest
	if err := httpx.DecodeJSON(w, r, maxAuthBody, &c); err != nil {
		return err
	}
	f := credentialErrors(api.Credentials{Username: c.Username, Password: c.Password})
	if strings.TrimSpace(c.SetupCode) == "" || len(c.SetupCode) > 64 {
		f = append(f, api.FieldError{Field: "setup_code", Message: "is required: it is in " + auth.SetupCodeFile + " in the server's data folder"})
	}
	if len(f) > 0 {
		return httpx.Validation(f...)
	}
	p, err := s.d.Auth.Setup(r.Context(), w, httpx.ClientIP(r), c.Username, c.Password, c.SetupCode)
	var ra *auth.LoginRetryAfter
	switch {
	case errors.Is(err, auth.ErrSetupDone):
		return httpx.Errorf(http.StatusConflict, api.CodeConflict, "the owner account already exists; sign in instead")
	case errors.As(err, &ra):
		return &httpx.Error{Status: http.StatusTooManyRequests, Code: api.CodeRateLimited,
			Message: "too many attempts; wait before trying again", RetryAfter: ratelimit.RetrySeconds(ra.Wait)}
	case errors.Is(err, auth.ErrSetupCode):
		s.audit(r, "owner.setup_refused", "", nil)
		return httpx.Validation(api.FieldError{Field: "setup_code",
			Message: "does not match the code in " + auth.SetupCodeFile + " in the server's data folder"})
	case err != nil:
		return err
	}
	s.audit(r, "owner.setup", "", map[string]any{"username": c.Username})
	httpx.WriteJSON(w, http.StatusCreated, stateOf(p, false))
	return nil
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) error {
	if s.d.Demo {
		return httpx.Errorf(http.StatusForbidden, api.CodeReadOnlyDemo, "the synthetic demo has no owner account")
	}
	var c api.Credentials
	if err := httpx.DecodeJSON(w, r, maxAuthBody, &c); err != nil {
		return err
	}
	if len(c.Username) > 64 || len(c.Password) > 512 {
		return httpx.Errorf(http.StatusUnauthorized, api.CodeUnauthenticated, "invalid username or password")
	}
	p, err := s.d.Auth.Login(r.Context(), w, httpx.ClientIP(r), c.Username, c.Password)
	var ra *auth.LoginRetryAfter
	switch {
	case errors.As(err, &ra):
		return &httpx.Error{Status: http.StatusTooManyRequests, Code: api.CodeRateLimited,
			Message: "too many sign-in attempts; wait before trying again", RetryAfter: ratelimit.RetrySeconds(ra.Wait)}
	case errors.Is(err, auth.ErrInvalidCredentials):
		s.audit(r, "owner.login_failed", "", nil)
		return httpx.Errorf(http.StatusUnauthorized, api.CodeUnauthenticated, "invalid username or password")
	case err != nil:
		return err
	}
	s.audit(r, "owner.login", "", nil)
	httpx.WriteJSON(w, http.StatusOK, stateOf(p, false))
	return nil
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) error {
	p, err := s.d.Auth.Resolve(r.Context(), r)
	if err != nil {
		return err
	}
	if p != nil && !auth.CheckCSRF(p, r) {
		return httpx.Errorf(http.StatusForbidden, api.CodeForbidden, "missing or invalid CSRF token")
	}
	if err := s.d.Auth.Logout(r.Context(), w, p); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
