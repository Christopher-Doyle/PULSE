package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
)

func TestParseServer(t *testing.T) {
	ok := map[string]string{
		"http://127.0.0.1:4320":     "http://127.0.0.1:4320",
		"http://localhost:4320/":    "http://localhost:4320",
		"http://[::1]:4320":         "http://[::1]:4320",
		"https://pulse.example.net": "https://pulse.example.net",
		" https://10.0.0.5:8443 ":   "https://10.0.0.5:8443",
	}
	for in, want := range ok {
		u, err := ParseServer(in)
		if err != nil || u.String() != want {
			t.Errorf("ParseServer(%q) = %v, %v; want %s", in, u, err, want)
		}
	}
	bad := []string{
		"http://192.168.1.10:4320", // plain http over a network
		"http://pulse.example.net",
		"ftp://127.0.0.1",
		"127.0.0.1:4320",
		"https://user:pw@pulse.example.net",
		"https://pulse.example.net/api",
		"https://pulse.example.net?x=1",
		"",
	}
	for _, in := range bad {
		if _, err := ParseServer(in); err == nil {
			t.Errorf("ParseServer(%q) accepted", in)
		}
	}
}

func TestCredentialsRoundTripPrivately(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "agent.json")
	c := Credentials{Server: "http://127.0.0.1:4320", DeviceID: "d1", AgentToken: "secret-token", Label: "box",
		RegisteredAt: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	if err := SaveCredentials(path, c); err != nil {
		t.Fatal(err)
	}
	got, err := LoadCredentials(path)
	if err != nil || got != c {
		t.Fatalf("load = %+v, %v", got, err)
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(path)
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %v; want 0600", st.Mode().Perm())
		}
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadCredentials(path); err == nil || !strings.Contains(err.Error(), "chmod 600") {
			t.Fatalf("a world-readable file must be refused, got %v", err)
		}
	}
	// Saving again replaces the file without leaving temporaries behind.
	if err := SaveCredentials(path, c); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("directory holds %d entries", len(entries))
	}
}

func TestMissingCredentialsExplainHowToRegister(t *testing.T) {
	_, err := LoadCredentials(filepath.Join(t.TempDir(), "none.json"))
	if !errors.Is(err, ErrNotRegistered) || !strings.Contains(err.Error(), "pulse-agent register") {
		t.Fatalf("err = %v", err)
	}
}

func TestTokenNeverAppearsInLogs(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	log.Info("registered", "credentials", Credentials{Server: "http://127.0.0.1:4320", DeviceID: "d1", AgentToken: "s3cr3t"})
	if strings.Contains(buf.String(), "s3cr3t") || !strings.Contains(buf.String(), "redacted") {
		t.Fatalf("log = %s", buf.String())
	}
}

func TestBackoffGrowsWithJitterAndHonoursRetryAfter(t *testing.T) {
	b := Backoff{Base: time.Second, Max: 8 * time.Second}
	half := func() float64 { return 0.5 }
	want := []time.Duration{750 * time.Millisecond, 1500 * time.Millisecond, 3 * time.Second, 6 * time.Second, 6 * time.Second}
	for i, w := range want {
		if got := b.Delay(i+1, 0, half); got != w {
			t.Errorf("attempt %d = %v; want %v", i+1, got, w)
		}
	}
	if got := b.Delay(1, 0, func() float64 { return 0 }); got != 500*time.Millisecond {
		t.Errorf("minimum = %v", got)
	}
	if got := b.Delay(1, 30*time.Second, half); got != 30*time.Second {
		t.Errorf("retry-after = %v", got)
	}
	if got := b.Delay(100, 0, func() float64 { return 0.999 }); got > b.Max {
		t.Errorf("capped = %v", got)
	}
}

func TestClientSendsBearerAndDecodesErrors(t *testing.T) {
	var gotAuth, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotUA = r.Header.Get("Authorization"), r.Header.Get("User-Agent")
		switch r.URL.Path {
		case "/api/v1/ingest":
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(api.ErrorResponse{Error: api.ErrorBody{Code: "rate_limited", Message: "slow down", CorrelationID: "c-1"}})
		case "/api/v1/agent/config":
			_ = json.NewEncoder(w).Encode(api.AgentConfig{DeviceID: "d1", SampleIntervalSec: 5})
		default:
			http.Redirect(w, r, "https://elsewhere.example/steal", http.StatusFound)
		}
	}))
	defer srv.Close()
	c, err := NewClient(srv.URL, "tok", "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	cfg, err := c.Config(ctx)
	if err != nil || cfg.SampleIntervalSec != 5 || gotAuth != "Bearer tok" || gotUA != "pulse-agent/1.2.3" {
		t.Fatalf("config = %+v, %v (auth %q, ua %q)", cfg, err, gotAuth, gotUA)
	}
	_, err = c.Send(ctx, api.IngestBatch{})
	var he *HTTPError
	if !errors.As(err, &he) || he.Status != 429 || he.RetryAfter != 7*time.Second || he.CorrelationID != "c-1" || Classify(err) != Retry {
		t.Fatalf("send err = %#v", err)
	}
	// Redirects are never followed, so the token cannot leak to another host.
	_, err = c.Register(ctx, api.RegisterRequest{})
	if !errors.As(err, &he) || he.Status != http.StatusFound || !strings.Contains(he.Message, "redirect") {
		t.Fatalf("redirect err = %v", err)
	}
}

func TestClassify(t *testing.T) {
	cases := map[int]Kind{401: Unauthorized, 403: Unauthorized, 400: Reject, 413: Reject, 422: Reject,
		429: Retry, 500: Retry, 503: Retry, 404: Retry}
	for status, want := range cases {
		if got := Classify(&HTTPError{Status: status}); got != want {
			t.Errorf("%d → %v; want %v", status, got, want)
		}
	}
	if Classify(errors.New("connection refused")) != Retry {
		t.Error("network errors are retried")
	}
}
