package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
	return NewManager(st, false, func() time.Time { return *now })
}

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
	p, err := m.Setup(ctx, w, "owner", "a long passphrase")
	if err != nil || p.Kind != KindOwner || p.ReadOnly() {
		t.Fatalf("setup = %+v, %v", p, err)
	}
	c := cookieFrom(t, w)
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie flags = %+v", c)
	}
	if _, err := m.Setup(ctx, httptest.NewRecorder(), "intruder", "another long passphrase"); !errors.Is(err, ErrSetupDone) {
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
	if _, err := m.Setup(ctx, httptest.NewRecorder(), "owner", "a long passphrase"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Login(ctx, httptest.NewRecorder(), "owner", "wrong passphrase!"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password = %v", err)
	}
	if _, err := m.Login(ctx, httptest.NewRecorder(), "nobody", "a long passphrase"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong user = %v", err)
	}
	for i := 0; i < 3; i++ {
		_, _ = m.Login(ctx, httptest.NewRecorder(), "owner", "wrong passphrase!")
	}
	_, err := m.Login(ctx, httptest.NewRecorder(), "owner", "a long passphrase")
	var ra *LoginRetryAfter
	if !errors.As(err, &ra) || ra.Wait <= 0 {
		t.Fatalf("6th attempt = %v, want rate limit", err)
	}
	now = now.Add(13 * time.Second)
	if _, err := m.Login(ctx, httptest.NewRecorder(), "owner", "a long passphrase"); err != nil {
		t.Fatalf("login after waiting = %v", err)
	}
}

func TestSessionExpiresAfterIdle(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	m := newManager(t, &now)
	w := httptest.NewRecorder()
	if _, err := m.StartDemo(ctx, w); err != nil {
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
