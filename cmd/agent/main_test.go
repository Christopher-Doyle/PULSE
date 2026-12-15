package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/agent"
	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/app"
	"github.com/Christopher-Doyle/PULSE/internal/collector"
	"github.com/Christopher-Doyle/PULSE/internal/config"
	"github.com/Christopher-Doyle/PULSE/internal/metrics"
	"github.com/Christopher-Doyle/PULSE/internal/testutil"
)

// server runs the real PULSE server on a fixed loopback port so it can be
// stopped and started again at the same address.
type server struct {
	t      *testing.T
	cfg    config.Config
	cancel context.CancelFunc
	done   chan error
	comp   *app.Components
	base   string
}

func newConfig(t *testing.T) config.Config {
	dir := testutil.TempDir(t)
	cfg, err := config.FromLookup(func(k string) (string, bool) {
		switch k {
		case "DATA_DIR":
			return filepath.Join(dir, "data"), true
		case "APP_ENV":
			return "test", true
		}
		return "", false
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Port = 0 // a free port, kept across restarts once chosen
	return cfg
}

func (s *server) start(prepare func(ctx context.Context, c *app.Components) error) {
	s.t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(s.cfg.Port))
	if err != nil {
		s.t.Fatal(err)
	}
	s.cfg.Port = ln.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.done = make(chan error, 1)
	s.t.Cleanup(s.stop) // also on a failed assertion, so the data dir can be removed
	ready := make(chan string, 1)
	go func() {
		s.done <- app.Run(ctx, app.Options{
			Config: s.cfg, Listener: ln, Log: slog.New(slog.DiscardHandler),
			Static: fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}},
			Prepare: func(ctx context.Context, c *app.Components) error {
				s.comp = c
				if prepare != nil {
					return prepare(ctx, c)
				}
				return nil
			},
			Ready: func(u string) { ready <- u },
		})
	}()
	select {
	case s.base = <-ready:
	case err := <-s.done:
		s.t.Fatal(err)
	case <-time.After(15 * time.Second):
		s.t.Fatal("server did not start")
	}
}

func (s *server) stop() {
	s.t.Helper()
	if s.cancel == nil {
		return
	}
	s.cancel()
	s.cancel = nil
	select {
	case err := <-s.done:
		if err != nil {
			s.t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		s.t.Fatal("server did not stop")
	}
}

// countingSampler wraps the real collector and counts the CPU samples it
// produced, so delivery can be checked against storage exactly.
type countingSampler struct {
	inner *collector.Collector
	mu    sync.Mutex
	cpu   int
}

func (c *countingSampler) Collect(ctx context.Context, now time.Time) ([]api.Sample, error) {
	s, err := c.inner.Collect(ctx, now)
	c.mu.Lock()
	for _, x := range s {
		if x.Name == metrics.CPUUtilisation {
			c.cpu++
		}
	}
	c.mu.Unlock()
	return s, err
}

// serverCadenceIgnored keeps the test's fast sampling period: the server
// would otherwise set its 5 s default.
type serverCadenceIgnored struct{ *agent.Client }

func (s serverCadenceIgnored) Config(ctx context.Context) (api.AgentConfig, error) {
	c, err := s.Client.Config(ctx)
	c.SampleIntervalSec = 0
	return c, err
}

// The acceptance scenario end to end, time-compressed: register through
// the command line, sample this machine without privileges, lose the
// server for a while, and check that every sample taken, including those
// taken during the outage, is stored exactly once.
func TestAgentAgainstTheRealServerThroughAnOutage(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end")
	}
	srv := &server{t: t, cfg: newConfig(t)}
	var regToken string
	srv.start(func(ctx context.Context, c *app.Components) error {
		tok, _, err := c.Ingest.NewRegistrationToken(ctx, "")
		regToken = tok
		return err
	})

	credPath := filepath.Join(testutil.TempDir(t), "agent.json")
	var out, errOut bytes.Buffer
	if code := run([]string{"register", "--server", srv.base, "--token", regToken, "--label", "e2e box", "--config", credPath}, &out, &errOut); code != 0 {
		t.Fatalf("register exit %d: %s", code, errOut.String())
	}
	creds, err := agent.LoadCredentials(credPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), creds.AgentToken) || !strings.Contains(out.String(), creds.DeviceID) {
		t.Fatalf("register output must name the device and never print the token:\n%s", out.String())
	}
	// The registration token was single-use.
	if code := run([]string{"register", "--server", srv.base, "--token", regToken, "--config", filepath.Join(t.TempDir(), "x.json")}, io.Discard, io.Discard); code == 0 {
		t.Fatal("a used registration token was accepted again")
	}

	client, err := agent.NewClient(creds.Server, creds.AgentToken, "e2e")
	if err != nil {
		t.Fatal(err)
	}
	sampler := &countingSampler{inner: collector.New(collector.System{}, collector.DefaultVolume())}
	r := agent.NewRunner(serverCadenceIgnored{client}, sampler, agent.Options{
		DeviceID: creds.DeviceID, Version: "e2e", Interval: 100 * time.Millisecond, FlushEvery: 300 * time.Millisecond,
		Backoff: agent.Backoff{Base: 50 * time.Millisecond, Max: 200 * time.Millisecond},
		Log:     slog.New(slog.NewTextHandler(tWriter{t}, nil)),
	})
	ctx, cancel := context.WithCancel(context.Background())
	agentDone := make(chan struct{})
	go func() { _ = r.Run(ctx); close(agentDone) }()

	time.Sleep(1500 * time.Millisecond)
	srv.stop()
	outageStart := time.Now()
	time.Sleep(2 * time.Second)
	if st := r.Stats(); st.Buffered == 0 || st.SendErrors == 0 {
		t.Fatalf("during the outage: %+v", st)
	}
	outageEnd := time.Now()
	srv.start(nil)
	deadline := time.Now().Add(15 * time.Second)
	for r.Stats().Buffered > 10 || r.Stats().State != api.StatusHealthy {
		if time.Now().After(deadline) {
			t.Fatalf("backlog not delivered: %+v", r.Stats())
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	<-agentDone // the final flush runs while the server is up

	if st := r.Stats(); st.Buffered != 0 || st.Dropped != 0 || st.Rejected != 0 {
		t.Fatalf("after shutdown: %+v", st)
	}
	qctx := context.Background()
	points, err := srv.comp.Store.QueryRaw(qctx, creds.DeviceID, metrics.CPUUtilisation,
		outageStart.Add(-time.Hour), time.Now().Add(time.Minute), 100000)
	if err != nil {
		t.Fatal(err)
	}
	sampler.mu.Lock()
	produced := sampler.cpu
	sampler.mu.Unlock()
	if len(points) != produced {
		t.Fatalf("stored %d CPU samples; the agent produced %d", len(points), produced)
	}
	during := 0
	for _, p := range points {
		if p.T.After(outageStart) && p.T.Before(outageEnd) {
			during++
		}
		if p.Avg < 0 || p.Avg > 100 {
			t.Fatalf("cpu %v out of range", p.Avg)
		}
	}
	if during < 10 {
		t.Fatalf("only %d samples from the 2 s outage were stored", during)
	}
	as, err := srv.comp.Store.GetAgentStatus(qctx, creds.DeviceID)
	if err != nil {
		t.Fatal(err)
	}
	if as.AgentVersion != "e2e" || as.SendErrors == 0 || as.DroppedSamples != 0 {
		t.Fatalf("agent status = %+v", as)
	}
	dev, err := srv.comp.Store.GetDevice(qctx, creds.DeviceID)
	if err != nil || dev.Label != "e2e box" {
		t.Fatalf("device = %+v, %v", dev, err)
	}
}

func TestStatusReportsWithoutTheToken(t *testing.T) {
	srv := &server{t: t, cfg: newConfig(t)}
	var regToken string
	srv.start(func(ctx context.Context, c *app.Components) error {
		tok, _, err := c.Ingest.NewRegistrationToken(ctx, "")
		regToken = tok
		return err
	})
	path := filepath.Join(testutil.TempDir(t), "agent.json")
	if code := run([]string{"register", "--server", srv.base, "--token", regToken, "--config", path}, io.Discard, io.Discard); code != 0 {
		t.Fatal("register failed")
	}
	creds, _ := agent.LoadCredentials(path)
	var out bytes.Buffer
	if code := run([]string{"status", "--config", path}, &out, io.Discard); code != 0 {
		t.Fatalf("status exit %d", code)
	}
	if !strings.Contains(out.String(), "token accepted") || strings.Contains(out.String(), creds.AgentToken) {
		t.Fatalf("status output:\n%s", out.String())
	}
}

func TestCommandLineErrors(t *testing.T) {
	cases := map[string][]string{
		"missing token":       {"register", "--server", "http://127.0.0.1:4320"},
		"plain http over LAN": {"register", "--server", "http://192.168.1.20:4320", "--token", "x"},
		"not registered":      {"run", "--config", filepath.Join(t.TempDir(), "none.json")},
		"unknown command":     {"exec", "whoami"},
	}
	for name, args := range cases {
		var errOut bytes.Buffer
		if code := run(args, io.Discard, &errOut); code == 0 {
			t.Errorf("%s: exit 0", name)
		} else if errOut.Len() == 0 {
			t.Errorf("%s: no message", name)
		}
	}
	var out bytes.Buffer
	if code := run([]string{"version"}, &out, io.Discard); code != 0 || !strings.HasPrefix(out.String(), "pulse-agent ") {
		t.Fatalf("version: %d %q", code, out.String())
	}
}

// tWriter sends log lines to the test log, shown only on failure or -v.
type tWriter struct{ t *testing.T }

func (w tWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimRight(string(p), "\n"))
	return len(p), nil
}
