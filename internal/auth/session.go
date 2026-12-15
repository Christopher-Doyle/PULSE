package auth

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/ids"
	"github.com/Christopher-Doyle/PULSE/internal/ratelimit"
	"github.com/Christopher-Doyle/PULSE/internal/store"
)

// CookieName is the session cookie.
const CookieName = "pulse_session"

// CSRFHeader must carry the session's CSRF token on mutations.
const CSRFHeader = "X-CSRF-Token"

// Session kinds.
const (
	KindOwner = "owner"
	KindDemo  = "demo"
)

// Session states reported to the dashboard.
const (
	StateSetupRequired = "setup_required"
	StateSignedOut     = "signed_out"
	StateOwner         = "owner"
	StateDemo          = "demo"
)

// Errors.
var (
	ErrInvalidCredentials = errors.New("auth: invalid username or password")
	ErrSetupDone          = errors.New("auth: owner already exists")
	ErrRateLimited        = errors.New("auth: too many attempts")
	ErrSetupCode          = errors.New("auth: wrong or missing setup code")
)

// Principal is the authenticated caller of a dashboard request.
type Principal struct {
	Kind     string
	Username string
	CSRF     string
	idHash   string
}

// ReadOnly reports whether the principal may not mutate anything.
func (p *Principal) ReadOnly() bool { return p.Kind != KindOwner }

// Manager creates and resolves sessions.
type Manager struct {
	st           *store.Store
	now          func() time.Time
	secureCookie bool
	idle         time.Duration
	// maxAge ends a session however active it is.
	maxAge time.Duration
	// perClient limits sign-in and setup attempts per client address;
	// global is a looser backstop that bounds password hashing overall.
	perClient, global *ratelimit.Limiter
	// demo limits new demo sessions per client address: each one is a
	// database row, created for any visitor without a cookie.
	demo      *ratelimit.Limiter
	setupCode SetupCode
	// dummyHash equalises timing when the username is wrong.
	dummyHash string
}

// NewManager returns a session manager. secureCookie sets the Secure flag
// (enable when serving over TLS).
func NewManager(st *store.Store, secureCookie bool, now func() time.Time) *Manager {
	if now == nil {
		now = time.Now
	}
	dummy, _ := HashPassword("dummy-password-for-timing")
	return &Manager{st: st, now: now, secureCookie: secureCookie, idle: 12 * time.Hour, maxAge: 7 * 24 * time.Hour,
		// Per client address: five attempts, then one every 12 seconds.
		perClient: ratelimit.New(1.0/12, 5, 1024).WithClock(now),
		demo:      ratelimit.New(1.0/6, 20, 1024).WithClock(now),
		// Overall: 30 at once, then one a second.
		global:    ratelimit.New(1, 30, 1).WithClock(now),
		dummyHash: dummy}
}

// WithSetupCode sets where the first-run setup code is kept. Without it,
// setup is refused.
func (m *Manager) WithSetupCode(c SetupCode) *Manager { m.setupCode = c; return m }

// SetupCode returns the setup code holder.
func (m *Manager) SetupCode() SetupCode { return m.setupCode }

// allow applies the attempt limits for one client address.
func (m *Manager) allow(client string) error {
	if ok, wait := m.perClient.Allow(client); !ok {
		return &LoginRetryAfter{Wait: wait}
	}
	if ok, wait := m.global.Allow("all"); !ok {
		return &LoginRetryAfter{Wait: wait}
	}
	return nil
}

// LoginRetryAfter reports how long a rate-limited caller must wait.
type LoginRetryAfter struct{ Wait time.Duration }

func (e *LoginRetryAfter) Error() string { return ErrRateLimited.Error() }
func (e *LoginRetryAfter) Unwrap() error { return ErrRateLimited }

func (m *Manager) setCookie(w http.ResponseWriter, value string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: CookieName, Value: value, Path: "/", Expires: expires,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: m.secureCookie,
	})
}

func (m *Manager) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: CookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: m.secureCookie,
	})
}

func (m *Manager) start(ctx context.Context, w http.ResponseWriter, kind, username string) (*Principal, error) {
	id := ids.NewToken(ids.SessionPrefix)
	now := m.now()
	p := &Principal{Kind: kind, Username: username, CSRF: ids.NewToken(""), idHash: ids.HashToken(id)}
	exp := now.Add(m.idle)
	if err := m.st.CreateSession(ctx, store.Session{IDHash: p.idHash, Kind: kind, CSRFToken: p.CSRF, CreatedAt: now, ExpiresAt: exp, LastSeen: now}); err != nil {
		return nil, err
	}
	m.setCookie(w, id, exp)
	return p, nil
}

// Setup creates the owner on first run and signs them in. It needs the
// one-time setup code; client is the caller's address, for rate limiting.
func (m *Manager) Setup(ctx context.Context, w http.ResponseWriter, client, username, password, code string) (*Principal, error) {
	if _, err := m.st.GetOwner(ctx); err == nil {
		return nil, ErrSetupDone
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if err := m.allow(client); err != nil {
		return nil, err
	}
	if !m.setupCode.Check(code) {
		return nil, ErrSetupCode
	}
	hash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	if err := m.st.CreateOwner(ctx, store.Owner{Username: username, PasswordHash: hash}); err != nil {
		if errors.Is(err, store.ErrOwnerExists) {
			return nil, ErrSetupDone
		}
		return nil, err
	}
	m.perClient.Reset(client)
	if err := m.setupCode.Remove(); err != nil {
		return nil, err
	}
	return m.start(ctx, w, KindOwner, username)
}

// Login verifies credentials and starts an owner session. client is the
// caller's address (never a forwarded-for header), for rate limiting.
func (m *Manager) Login(ctx context.Context, w http.ResponseWriter, client, username, password string) (*Principal, error) {
	if err := m.allow(client); err != nil {
		return nil, err
	}
	owner, err := m.st.GetOwner(ctx)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	hash := owner.PasswordHash
	if err != nil {
		hash = m.dummyHash
	}
	ok, verr := VerifyPassword(password, hash)
	if verr != nil || !ok || err != nil || !ids.EqualHash(username, owner.Username) {
		return nil, ErrInvalidCredentials
	}
	m.perClient.Reset(client)
	return m.start(ctx, w, KindOwner, owner.Username)
}

// StartDemo issues a read-only demo session. client is the caller's
// address, for rate limiting.
func (m *Manager) StartDemo(ctx context.Context, w http.ResponseWriter, client string) (*Principal, error) {
	if ok, wait := m.demo.Allow(client); !ok {
		return nil, &LoginRetryAfter{Wait: wait}
	}
	return m.start(ctx, w, KindDemo, "")
}

// Resolve returns the request's principal, or nil without a valid session.
func (m *Manager) Resolve(ctx context.Context, r *http.Request) (*Principal, error) {
	c, err := r.Cookie(CookieName)
	if err != nil || !ids.WellFormedToken(c.Value, ids.SessionPrefix) {
		return nil, nil
	}
	h := ids.HashToken(c.Value)
	now := m.now()
	se, err := m.st.GetSession(ctx, h, now)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if now.Sub(se.CreatedAt) > m.maxAge {
		_ = m.st.DeleteSession(ctx, h)
		return nil, nil
	}
	p := &Principal{Kind: se.Kind, CSRF: se.CSRFToken, idHash: h}
	if se.Kind == KindOwner {
		if o, err := m.st.GetOwner(ctx); err == nil {
			p.Username = o.Username
		}
	}
	// Slide the expiry at most once a minute to limit writes.
	if now.Sub(se.LastSeen) > time.Minute {
		_ = m.st.TouchSession(ctx, h, now, now.Add(m.idle))
	}
	return p, nil
}

// Logout ends the session.
func (m *Manager) Logout(ctx context.Context, w http.ResponseWriter, p *Principal) error {
	m.clearCookie(w)
	if p == nil {
		return nil
	}
	return m.st.DeleteSession(ctx, p.idHash)
}

// CheckCSRF compares the header token with the session's in constant time.
func CheckCSRF(p *Principal, r *http.Request) bool {
	got := r.Header.Get(CSRFHeader)
	return p != nil && got != "" && ids.EqualHash(got, p.CSRF)
}

// NeedsSetup reports whether no owner exists yet.
func (m *Manager) NeedsSetup(ctx context.Context) (bool, error) {
	_, err := m.st.GetOwner(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return true, nil
	}
	return false, err
}
