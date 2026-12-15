package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/config"
	"github.com/Christopher-Doyle/PULSE/internal/testutil"
)

func testConfig(t *testing.T, demo bool) config.Config {
	t.Helper()
	dir := testutil.TempDir(t)
	cfg, err := config.FromLookup(func(k string) (string, bool) {
		switch k {
		case "DATA_DIR":
			return filepath.Join(dir, "data"), true
		case "APP_ENV":
			return "test", true
		}
		return "", false
	}, demo)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// The assembled server migrates a fresh database, answers readiness and
// shuts down cleanly when its context ends.
func TestRunServesAndShutsDown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(t, false)
	cfg.Port = ln.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan string, 1)
	errc := make(chan error, 1)
	go func() {
		errc <- Run(ctx, Options{
			Config: cfg, Listener: ln,
			Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
			Static: fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}},
			Ready:  func(u string) { ready <- u },
		})
	}()
	var base string
	select {
	case base = <-ready:
	case err := <-errc:
		t.Fatal(err)
	case <-time.After(10 * time.Second):
		t.Fatal("server did not become ready")
	}

	// Readiness flips once the worker's first rollup lands.
	deadline := time.Now().Add(5 * time.Second)
	var body map[string]any
	for {
		resp, err := http.Get(base + "/health/ready")
		if err != nil {
			t.Fatal(err)
		}
		body = map[string]any{}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if resp.StatusCode == 200 || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if body["status"] != "ready" {
		t.Fatalf("ready = %v", body)
	}

	// The live stream is mounted and needs a session.
	resp, err := http.Get(base + "/api/v1/live")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("live without session = %d", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-errc:
		if err != nil {
			t.Fatalf("Run returned %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("shutdown timed out")
	}
}

func TestOpenRefusesUnwritableDataDir(t *testing.T) {
	cfg := testConfig(t, false)
	cfg.DataDir = filepath.Join(testutil.TempDir(t), "file")
	cfg.DatabasePath = filepath.Join(cfg.DataDir, "pulse.db")
	if err := writeFile(cfg.DataDir); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), Options{Config: cfg}); err == nil {
		t.Fatal("expected an error when the data directory is a file")
	}
}

func writeFile(path string) error {
	return os.WriteFile(path, []byte("x"), 0o600)
}
