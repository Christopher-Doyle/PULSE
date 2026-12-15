package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/store"
	"github.com/Christopher-Doyle/PULSE/internal/testutil"
)

func newManager(t *testing.T, now *time.Time) *Manager {
	t.Helper()
	st, err := store.Open(filepath.Join(testutil.TempDir(t), "a.db"), store.Options{Now: func() time.Time { return *now }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	m := NewManager(st, false, func() time.Time { return *now }).
		WithSetupCode(SetupCode{Path: filepath.Join(testutil.TempDir(t), SetupCodeFile)})
	if _, err := m.SetupCode().Ensure(); err != nil {
		t.Fatal(err)
	}
	return m
}

// code reads the current setup code, as the owner would from the file.
func code(t *testing.T, m *Manager) string {
	t.Helper()
	b, err := os.ReadFile(m.SetupCode().Path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const client = "192.0.2.1"

func cookieFrom(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == CookieName {
			return c
		}
	}
	t.Fatal("no session cookie set")
	return nil
}

func TestSetupLoginResolveLogout(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	m := newManager(t, &now)
	if need, _ := m.NeedsSetup(ctx); !need {
		t.Fatal("fresh install must need setup")
	}
	w := httptest.NewRecorder()
	p, err := m.Setup(ctx, w, client, "owner", "a long passphrase", code(t, m))
	if err != nil || p.Kind != KindOwner || p.ReadOnly() {
		t.Fatalf("setup = %+v, %v", p, err)
	}
	c := cookieFrom(t, w)
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie flags = %+v", c)
	}
	if _, err := m.Setup(ctx, httptest.NewRecorder(), client, "intruder", "another long passphrase", "anything"); !errors.Is(err, ErrSetupDone) {
		t.Fatalf("second setup = %v", err)
	}

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(c)
	got, err := m.Resolve(ctx, r)
	if err != nil || got == nil || got.Username != "owner" || got.CSRF != p.CSRF {
		t.Fatalf("resolve = %+v, %v", got, err)
	}
	r.Header.Set(CSRFHeader, p.CSRF)
	if !CheckCSRF(got, r) {
		t.Fatal("valid CSRF token rejected")
	}
	r.Header.Set(CSRFHeader, "forged")
	if CheckCSRF(got, r) {
		t.Fatal("forged CSRF token accepted")
	}

	if err := m.Logout(ctx, httptest.NewRecorder(), got); err != nil {
		t.Fatal(err)
	}
	if again, _ := m.Resolve(ctx, r); again != nil {
		t.Fatal("session still valid after logout")
	}
}

func TestLoginRejectsWrongCredentialsAndRateLimits(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	m := newManager(t, &now)
	if _, err := m.Setup(ctx, httptest.NewRecorder(), client, "owner", "a long passphrase", code(t, m)); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Login(ctx, httptest.NewRecorder(), client, "owner", "wrong passphrase!"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password = %v", err)
	}
	if _, err := m.Login(ctx, httptest.NewRecorder(), client, "nobody", "a long passphrase"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong user = %v", err)
	}
	for i := 0; i < 3; i++ {
		_, _ = m.Login(ctx, httptest.NewRecorder(), client, "owner", "wrong passphrase!")
	}
	_, err := m.Login(ctx, httptest.NewRecorder(), client, "owner", "a long passphrase")
	var ra *LoginRetryAfter
	if !errors.As(err, &ra) || ra.Wait <= 0 {
		t.Fatalf("6th attempt = %v, want rate limit", err)
	}
	now = now.Add(13 * time.Second)
	if _, err := m.Login(ctx, httptest.NewRecorder(), client, "owner", "a long passphrase"); err != nil {
		t.Fatalf("login after waiting = %v", err)
	}
}

func TestSessionExpiresAfterIdle(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	m := newManager(t, &now)
	w := httptest.NewRecorder()
	if _, err := m.StartDemo(ctx, w, client); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(cookieFrom(t, w))
	if p, _ := m.Resolve(ctx, r); p == nil || !p.ReadOnly() || p.Kind != KindDemo {
		t.Fatalf("demo principal = %+v", p)
	}
	now = now.Add(13 * time.Hour)
	if p, _ := m.Resolve(ctx, r); p != nil {
		t.Fatal("session survived idle timeout")
	}
}

func TestResolveIgnoresMalformedCookies(t *testing.T) {
	now := time.Now()
	m := newManager(t, &now)
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(&http.Cookie{Name: CookieName, Value: "' OR 1=1 --"})
	if p, err := m.Resolve(context.Background(), r); p != nil || err != nil {
		t.Fatalf("p=%v err=%v", p, err)
	}
}

func TestSetupNeedsTheCodeFromTheDataDirectory(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	m := newManager(t, &now)
	good := code(t, m)
	for _, bad := range []string{"", "ABCD-EFGH", good + "X"} {
		if _, err := m.Setup(ctx, httptest.NewRecorder(), client, "owner", "a long passphrase", bad); !errors.Is(err, ErrSetupCode) {
			t.Fatalf("setup with code %q = %v", bad, err)
		}
	}
	if need, _ := m.NeedsSetup(ctx); !need {
		t.Fatal("a refused setup created the owner")
	}
	// Case, spaces and dashes do not matter.
	loose := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(good), "-", " "))
	if _, err := m.Setup(ctx, httptest.NewRecorder(), "192.0.2.9", "owner", "a long passphrase", loose); err != nil {
		t.Fatalf("setup with the code = %v", err)
	}
	if _, err := os.Stat(m.SetupCode().Path); !os.IsNotExist(err) {
		t.Fatalf("the setup code file must be removed after setup: %v", err)
	}
}

func TestSetupWithoutACodeFileIsRefused(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	m := newManager(t, &now)
	good := code(t, m)
	if err := m.SetupCode().Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Setup(ctx, httptest.NewRecorder(), client, "owner", "a long passphrase", good); !errors.Is(err, ErrSetupCode) {
		t.Fatalf("setup after the file was removed = %v", err)
	}
	if err := m.SetupCode().Renew(); err != nil || code(t, m) == good {
		t.Fatalf("renew must write a different code: %v", err)
	}
}

// Failed sign-ins from one address must not lock out the owner signing in
// from another (forwarded-for headers are never consulted).
func TestSignInLimitsArePerClientAddress(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	m := newManager(t, &now)
	if _, err := m.Setup(ctx, httptest.NewRecorder(), client, "owner", "a long passphrase", code(t, m)); err != nil {
		t.Fatal(err)
	}
	const attacker = "203.0.113.7"
	for range 5 {
		_, _ = m.Login(ctx, httptest.NewRecorder(), attacker, "owner", "wrong passphrase!")
	}
	var ra *LoginRetryAfter
	if _, err := m.Login(ctx, httptest.NewRecorder(), attacker, "owner", "a long passphrase"); !errors.As(err, &ra) {
		t.Fatalf("attacker's 6th attempt = %v, want rate limit", err)
	}
	if _, err := m.Login(ctx, httptest.NewRecorder(), client, "owner", "a long passphrase"); err != nil {
		t.Fatalf("owner locked out by another address: %v", err)
	}
}

func TestSessionHasAnAbsoluteLifetime(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	m := newManager(t, &now)
	w := httptest.NewRecorder()
	if _, err := m.Setup(ctx, w, client, "owner", "a long passphrase", code(t, m)); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(cookieFrom(t, w))
	// Used every hour, the session slides, but not past seven days.
	for h := 1; h <= 7*24; h++ {
		now = now.Add(time.Hour)
		if p, _ := m.Resolve(ctx, r); p == nil {
			t.Fatalf("session ended after %d active hours", h)
		}
	}
	now = now.Add(time.Hour)
	if p, _ := m.Resolve(ctx, r); p != nil {
		t.Fatal("session outlived its seven-day maximum")
	}
}

// Each demo session is a database row, so one address cannot mint them
// without limit; others are unaffected.
func TestDemoSessionsAreLimitedPerAddress(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	m := newManager(t, &now)
	ctx := context.Background()
	var limited bool
	for range 40 {
		if _, err := m.StartDemo(ctx, httptest.NewRecorder(), client); err != nil {
			var ra *LoginRetryAfter
			if !errors.As(err, &ra) || ra.Wait <= 0 {
				t.Fatalf("err = %v", err)
			}
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("40 demo sessions from one address were all accepted")
	}
	if _, err := m.StartDemo(ctx, httptest.NewRecorder(), "198.51.100.1"); err != nil {
		t.Fatalf("another address was refused: %v", err)
	}
}
