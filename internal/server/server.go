// Package server wires the HTTP API, the live stream and the embedded
// dashboard behind the security middleware.
package server

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/auth"
	"github.com/Christopher-Doyle/PULSE/internal/httpx"
	"github.com/Christopher-Doyle/PULSE/internal/ingest"
	"github.com/Christopher-Doyle/PULSE/internal/settings"
	"github.com/Christopher-Doyle/PULSE/internal/store"
)

// Live is the event stream (implemented by internal/stream).
type Live interface {
	// Serve streams events until the client leaves or stillValid, asked
	// periodically, returns false.
	Serve(w http.ResponseWriter, r *http.Request, stillValid func() bool)
	Cursor() string
	Clients() int
	QueueDepth() int
}

// Alerts evaluates rules and owns alert state (implemented by
// internal/alerts). Errors it returns are already HTTP-shaped.
type Alerts interface {
	ActiveCounts(ctx context.Context) (map[string]int, error)
	Active(ctx context.Context) ([]api.AlertView, error)
	List(ctx context.Context, f store.AlertFilter) ([]api.AlertView, error)
	Get(ctx context.Context, id string) (api.AlertDetail, error)
	Acknowledge(ctx context.Context, id, by string) (api.AlertView, error)
	Rules(ctx context.Context) ([]api.AlertRuleView, error)
	PutRule(ctx context.Context, id string, in api.AlertRuleInput) (api.AlertRuleView, bool, error)
	DeleteRule(ctx context.Context, id string) error
}

// Deps are the collaborators a Server needs.
type Deps struct {
	Store    *store.Store
	Settings *settings.Service
	Ingest   *ingest.Service
	Auth     *auth.Manager
	Live     Live
	Alerts   Alerts
	Static   fs.FS
	Logger   *slog.Logger
	Now      func() time.Time
	// Hosts and Origins are the allowlists from AllowedHosts/AllowedOrigins.
	Hosts   map[string]bool
	Origins map[string]bool
	TLS     bool
	Demo    bool
	// Extra lets later components register additional owner routes.
	Extra func(mux *http.ServeMux, wrap func(httpx.Handler) http.Handler)
}

// Server is the HTTP front end.
type Server struct {
	d          Deps
	mux        *http.ServeMux
	lastRollup atomic.Int64 // unix ms of the last successful rollup
	workerErr  atomic.Value // string
}

// New builds the server and its routes.
func New(d Deps) *Server {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	s := &Server{d: d, mux: http.NewServeMux()}
	s.workerErr.Store("")
	s.routes()
	return s
}

// Handler returns the full middleware chain.
func (s *Server) Handler() http.Handler {
	var h http.Handler = s.mux
	h = originCheck(s.d.Origins, h)
	h = securityHeaders(s.d.TLS, h)
	h = hostAllowlist(s.d.Hosts, h)
	return withCorrelation(s.d.Logger, h)
}

// RecordRollup lets the maintenance worker report its progress to /health/ready.
func (s *Server) RecordRollup(at time.Time, err error) {
	if err != nil {
		s.workerErr.Store(err.Error())
		return
	}
	s.workerErr.Store("")
	s.lastRollup.Store(at.UnixMilli())
}

// authed resolves the session, requires one, keeps demo sessions read-only
// and checks the CSRF token on every mutation.
func (s *Server) authed(h httpx.Handler) http.Handler {
	return httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		p, err := s.d.Auth.Resolve(r.Context(), r)
		if err != nil {
			return err
		}
		if p == nil {
			return httpx.Errorf(http.StatusUnauthorized, api.CodeUnauthenticated, "sign in to continue")
		}
		if !safeMethod(r.Method) {
			if p.ReadOnly() {
				return httpx.Errorf(http.StatusForbidden, api.CodeReadOnlyDemo, "the synthetic demo is read-only")
			}
			if !auth.CheckCSRF(p, r) {
				return httpx.Errorf(http.StatusForbidden, api.CodeForbidden, "missing or invalid CSRF token")
			}
		}
		return h(w, r.WithContext(context.WithValue(r.Context(), principalKey, p)))
	})
}

func (s *Server) routes() {
	m := s.mux
	m.Handle("GET /health", httpx.Handler(s.health))
	m.Handle("GET /health/ready", httpx.Handler(s.ready))

	m.Handle("GET /api/v1/auth/session", httpx.Handler(s.sessionState))
	m.Handle("POST /api/v1/auth/setup", httpx.Handler(s.setup))
	m.Handle("POST /api/v1/auth/login", httpx.Handler(s.login))
	m.Handle("POST /api/v1/auth/logout", httpx.Handler(s.logout))

	m.Handle("POST /api/v1/ingest", httpx.Handler(s.ingest))
	m.Handle("GET /api/v1/agent/config", httpx.Handler(s.agentConfig))
	m.Handle("POST /api/v1/devices/register", httpx.Handler(s.register))

	m.Handle("GET /api/v1/registration-tokens", s.authed(s.listRegistrationTokens))
	m.Handle("POST /api/v1/registration-tokens", s.authed(s.createRegistrationToken))
	m.Handle("GET /api/v1/devices", s.authed(s.listDevices))
	m.Handle("GET /api/v1/devices/{id}", s.authed(s.getDevice))
	m.Handle("PATCH /api/v1/devices/{id}", s.authed(s.patchDevice))
	m.Handle("DELETE /api/v1/devices/{id}", s.authed(s.deleteDevice))
	m.Handle("GET /api/v1/overview", s.authed(s.overview))
	m.Handle("GET /api/v1/metric-definitions", s.authed(s.metricDefinitions))
	m.Handle("GET /api/v1/metrics/query", s.authed(s.queryMetrics))
	m.Handle("GET /api/v1/metrics/export", s.authed(s.exportMetrics))
	m.Handle("GET /api/v1/settings", s.authed(s.getSettings))
	m.Handle("PUT /api/v1/settings", s.authed(s.putSettings))
	m.Handle("POST /api/v1/data/purge", s.authed(s.purge))
	m.Handle("GET /api/v1/service-targets", s.authed(s.listTargets))
	m.Handle("PUT /api/v1/service-targets/{id}", s.authed(s.putTarget))
	m.Handle("DELETE /api/v1/service-targets/{id}", s.authed(s.deleteTarget))
	m.Handle("GET /api/v1/service-targets/{id}/checks", s.authed(s.listChecks))
	if s.d.Live != nil {
		m.Handle("GET /api/v1/live", s.authed(func(w http.ResponseWriter, r *http.Request) error {
			// A stream outlives the request that authorised it, so the
			// session is re-checked at every heartbeat: signing out, a
			// reset owner or an expired session ends the stream. A
			// database error does not.
			s.d.Live.Serve(w, r, func() bool {
				p, err := s.d.Auth.Resolve(r.Context(), r)
				return err != nil || p != nil
			})
			return nil
		}))
	}
	if s.d.Alerts != nil {
		m.Handle("GET /api/v1/alerts", s.authed(s.listAlerts))
		m.Handle("GET /api/v1/alerts/{id}", s.authed(s.getAlert))
		m.Handle("POST /api/v1/alerts/{id}/ack", s.authed(s.ackAlert))
		m.Handle("GET /api/v1/alert-rules", s.authed(s.listAlertRules))
		m.Handle("PUT /api/v1/alert-rules/{id}", s.authed(s.putAlertRule))
		m.Handle("DELETE /api/v1/alert-rules/{id}", s.authed(s.deleteAlertRule))
	}
	if s.d.Extra != nil {
		s.d.Extra(m, s.authed)
	}
	m.Handle("/api/", httpx.Handler(func(http.ResponseWriter, *http.Request) error {
		return httpx.Errorf(http.StatusNotFound, api.CodeNotFound, "no such endpoint")
	}))
	m.Handle("/", s.static())
}

func (s *Server) audit(r *http.Request, action, resource string, detail map[string]any) {
	actor := "system"
	if p := principal(r.Context()); p != nil {
		actor = p.Kind
		if p.Username != "" {
			actor = p.Kind + ":" + p.Username
		}
	}
	if err := s.d.Store.Audit(r.Context(), store.AuditEvent{Actor: actor, Action: action, ResourceID: resource,
		CorrelationID: httpx.CorrelationID(r.Context()), Detail: detail}); err != nil {
		s.d.Logger.Error("audit write failed", "action", action, "err", err)
	}
}
