// Command loadgen replays a fleet of agents against a running pulse-server
// and records the server's (and optionally a real agent's) CPU and memory.
// It is a test tool for docs/benchmark.md and is not shipped.
//
// It needs a server with a fresh data directory: it completes the owner
// setup with a random password it never prints, then creates a
// registration token for, and registers, each of -devices agents. Each agent then sends what the real
// agent sends at the default settings (7 metrics every 5 s, one batch every
// 10 s), using the agent's own HTTP client. With -speed above 1 the timeline
// is compressed: batches go out faster, stamped with the simulated times,
// which end at the real "now" so none is in the future.
//
// With -agent it also registers and runs one real pulse-agent beside the
// replay (in real time: the agent is never time-compressed) and samples its
// CPU and memory too.
//
//	loadgen -server http://127.0.0.1:4322 -devices 10 -duration 30m -speed 20 \
//	        -watch server=1234 -data ./bench-data -agent ./bin/pulse-agent.exe
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/process"

	"github.com/Christopher-Doyle/PULSE/internal/agent"
	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/demo"
	"github.com/Christopher-Doyle/PULSE/internal/ids"
	"github.com/Christopher-Doyle/PULSE/internal/metrics"
)

const (
	step      = 5 * time.Second  // the agent's default sample interval
	flushStep = 10 * time.Second // the agent's flush interval
)

type result struct {
	Started         time.Time          `json:"started"`
	WallSec         float64            `json:"wall_sec"`
	SimulatedSec    float64            `json:"simulated_sec"`
	Speed           float64            `json:"speed"`
	Devices         int                `json:"devices"`
	Batches         int                `json:"batches"`
	SamplesSent     int                `json:"samples_sent"`
	SamplesAccepted int                `json:"samples_accepted"`
	Errors          int                `json:"errors"`
	FirstError      string             `json:"first_error,omitempty"`
	LatencyMS       map[string]float64 `json:"ingest_latency_ms"`
	// SlowBatches lists requests over 250 ms: seconds after the start, ms.
	SlowBatches [][2]float64         `json:"slow_batches,omitempty"`
	Processes   map[string]procStats `json:"processes"`
	DataBytes   int64                `json:"data_dir_bytes,omitempty"`
	Host        map[string]string    `json:"host"`
}

type procStats struct {
	PID         int32   `json:"pid"`
	CPUAvgPct   float64 `json:"cpu_avg_pct_of_one_core"`
	CPUPeakPct  float64 `json:"cpu_peak_pct_of_one_core"`
	RSSAvgMiB   float64 `json:"rss_avg_mib"`
	RSSPeakMiB  float64 `json:"rss_peak_mib"`
	CPUTotalSec float64 `json:"cpu_total_sec"`
	Samples     int     `json:"samples"`
}

func main() {
	server := flag.String("server", "http://127.0.0.1:4322", "server origin")
	devices := flag.Int("devices", 10, "simulated agents")
	duration := flag.Duration("duration", 30*time.Minute, "simulated time to replay")
	speed := flag.Float64("speed", 1, "time compression factor (1 = real time)")
	watch := flag.String("watch", "", "processes to sample, as name=pid[,name=pid]")
	dataDir := flag.String("data", "", "the server's data directory: for the setup code and the database size")
	out := flag.String("out", "", "write the result as JSON to this file")
	agentExe := flag.String("agent", "", "also run this pulse-agent binary beside the replay and sample it")
	flag.Parse()
	if *speed < 1 || *devices < 1 || *duration < flushStep {
		fmt.Fprintln(os.Stderr, "loadgen: -speed must be >= 1, -devices >= 1, -duration >= 10s")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	res, err := run(ctx, *server, *devices, *duration, *speed, *watch, *dataDir, *agentExe)
	if err != nil {
		fmt.Fprintln(os.Stderr, "loadgen:", err)
		os.Exit(1)
	}
	enc, _ := json.MarshalIndent(res, "", "  ")
	fmt.Println(string(enc))
	if *out != "" {
		if err := os.WriteFile(*out, append(enc, '\n'), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "loadgen:", err)
			os.Exit(1)
		}
	}
}

func run(ctx context.Context, server string, n int, duration time.Duration, speed float64, watch, dataDir, agentExe string) (*result, error) {
	watched, err := parseWatch(watch)
	if err != nil {
		return nil, err
	}
	if dataDir == "" {
		return nil, errors.New("-data is required: owner setup reads the setup code the server writes there")
	}
	code, err := os.ReadFile(filepath.Join(dataDir, "setup-code.txt"))
	if err != nil {
		return nil, fmt.Errorf("reading the setup code (the server needs a fresh data directory): %w", err)
	}
	owner, err := setupOwner(ctx, server, string(code))
	if err != nil {
		return nil, err
	}
	// The real agent registers first: registration is rate limited, and
	// only the simulated registrations below wait and retry.
	if agentExe != "" {
		p, stopAgent, err := startAgent(ctx, owner, server, agentExe)
		if err != nil {
			return nil, err
		}
		defer stopAgent()
		watched["agent"] = p
	}
	tokens, err := enrol(ctx, owner, server, n)
	if err != nil {
		return nil, err
	}

	res := &result{Started: time.Now().UTC(), Speed: speed, Devices: n, SimulatedSec: duration.Seconds(),
		Processes: map[string]procStats{}, Host: host()}
	wall := time.Duration(float64(duration) / speed)
	// Simulated time t maps to real time so that the last batch is stamped
	// no later than the moment it is sent.
	begin := time.Now()
	simStart := begin.Add(-duration).Add(wall).Truncate(step)

	sampleCtx, stopSampling := context.WithCancel(ctx)
	statsDone := make(chan map[string]procStats, 1)
	go func() { statsDone <- sample(sampleCtx, watched) }()

	var mu sync.Mutex
	var latencies []float64
	var wg sync.WaitGroup
	for i, reg := range tokens {
		wg.Add(1)
		go func() {
			defer wg.Done()
			client, err := agent.NewClient(server, reg.AgentToken, "loadgen")
			if err != nil {
				mu.Lock()
				res.Errors++
				res.FirstError = err.Error()
				mu.Unlock()
				return
			}
			model := demo.Fleet[i%len(demo.Fleet)]
			var seq int64
			started := simStart
			// Stagger devices across the flush interval, as real agents are.
			offset := time.Duration(i) * flushStep / time.Duration(n)
			for sim := simStart.Add(flushStep); !sim.After(simStart.Add(duration)); sim = sim.Add(flushStep) {
				due := begin.Add(time.Duration(float64(sim.Sub(simStart)+offset) / speed))
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Until(due)):
				}
				var samples []api.Sample
				for t := sim.Add(-flushStep).Add(step); !t.After(sim); t = t.Add(step) {
					vals := model.Values(t)
					for _, m := range metrics.Builtin() {
						seq++
						samples = append(samples, api.Sample{Name: m.Name, Unit: m.Unit, Value: vals[m.Name], ObservedAt: t.UTC(), Seq: seq})
					}
				}
				batch := api.IngestBatch{DeviceID: reg.DeviceID, BatchID: ids.NewUUID(), Samples: samples,
					Agent: &api.AgentReport{Version: "loadgen", State: api.StatusHealthy, StartedAt: started.UTC()}}
				t0 := time.Now()
				r, err := client.Send(ctx, batch)
				ms := float64(time.Since(t0).Microseconds()) / 1000
				mu.Lock()
				res.Batches++
				res.SamplesSent += len(samples)
				latencies = append(latencies, ms)
				if ms > 250 && len(res.SlowBatches) < 200 {
					res.SlowBatches = append(res.SlowBatches, [2]float64{round(t0.Sub(begin).Seconds()), ms})
				}
				if err != nil {
					if ctx.Err() == nil {
						res.Errors++
						if res.FirstError == "" {
							res.FirstError = err.Error()
						}
					}
				} else {
					res.SamplesAccepted += r.Accepted
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	// Keep sampling a little past the last batch so background work
	// (rollups, alert evaluation) is included.
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
	}
	stopSampling()
	res.Processes = <-statsDone
	res.WallSec = time.Since(begin).Seconds()
	res.LatencyMS = percentiles(latencies)
	if dataDir != "" {
		res.DataBytes = dirSize(dataDir)
	}
	return res, nil
}

// session is the owner's signed-in HTTP client.
type session struct {
	hc   *http.Client
	csrf string
}

func (s session) registrationToken(ctx context.Context, server string) (string, error) {
	var tok api.RegistrationTokenView
	if err := call(ctx, s.hc, server, s.csrf, http.MethodPost, "/api/v1/registration-tokens", map[string]any{}, &tok); err != nil {
		return "", fmt.Errorf("creating a registration token: %w", err)
	}
	return tok.Token, nil
}

// setupOwner completes the owner setup on a fresh server with a random
// password that is never printed.
func setupOwner(ctx context.Context, server, code string) (session, error) {
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	pw := make([]byte, 24)
	if _, err := rand.Read(pw); err != nil {
		return session{}, err
	}
	var st api.SessionState
	if err := call(ctx, hc, server, "", http.MethodPost, "/api/v1/auth/setup",
		api.SetupRequest{Username: "loadgen", Password: base64.RawURLEncoding.EncodeToString(pw), SetupCode: code}, &st); err != nil {
		return session{}, fmt.Errorf("owner setup (the server needs a fresh data directory): %w", err)
	}
	return session{hc: hc, csrf: st.CSRFToken}, nil
}

// enrol registers n simulated agents, each with its own single-use
// registration token.
func enrol(ctx context.Context, owner session, server string, n int) ([]api.RegisterResponse, error) {
	client, err := agent.NewClient(server, "", "loadgen")
	if err != nil {
		return nil, err
	}
	out := make([]api.RegisterResponse, 0, n)
	for i := range n {
		// Registration tokens are single-use: one per device.
		tok, err := owner.registrationToken(ctx, server)
		if err != nil {
			return nil, err
		}
		var r api.RegisterResponse
		for attempt := 0; ; attempt++ {
			r, err = client.Register(ctx, api.RegisterRequest{RegistrationToken: tok,
				Label: fmt.Sprintf("load-%02d", i+1), Platform: "loadgen", AgentVersion: "loadgen"})
			var he *agent.HTTPError
			if errors.As(err, &he) && he.Status == http.StatusTooManyRequests && attempt < 10 {
				time.Sleep(max(he.RetryAfter, time.Second))
				continue
			}
			break
		}
		if err != nil {
			return nil, fmt.Errorf("registering device %d: %w", i+1, err)
		}
		out = append(out, r)
	}
	return out, nil
}

// startAgent registers and starts a real agent with a credentials file in
// a temporary directory. The registration token goes through the
// environment, not the command line.
func startAgent(ctx context.Context, owner session, server, exe string) (*process.Process, func(), error) {
	tok, err := owner.registrationToken(ctx, server)
	if err != nil {
		return nil, nil, err
	}
	dir, err := os.MkdirTemp("", "loadgen-agent-")
	if err != nil {
		return nil, nil, err
	}
	cfg := filepath.Join(dir, "agent.json")
	reg := exec.CommandContext(ctx, exe, "register", "--config", cfg, "--server", server, "--label", "bench-agent")
	reg.Env = append(os.Environ(), "PULSE_REGISTRATION_TOKEN="+tok)
	if out, err := reg.CombinedOutput(); err != nil {
		os.RemoveAll(dir)
		return nil, nil, fmt.Errorf("registering the real agent: %w: %s", err, strings.TrimSpace(string(out)))
	}
	cmd := exec.Command(exe, "run", "--config", cfg, "--log-level", "warn")
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		os.RemoveAll(dir)
		return nil, nil, err
	}
	stop := func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		os.RemoveAll(dir)
	}
	p, err := process.NewProcess(int32(cmd.Process.Pid))
	if err != nil {
		stop()
		return nil, nil, err
	}
	return p, stop, nil
}

func call(ctx context.Context, hc *http.Client, server, csrf, method, path string, body, dst any) error {
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, method, server+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", server)
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %d %s", method, path, resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return json.Unmarshal(data, dst)
}

func parseWatch(spec string) (map[string]*process.Process, error) {
	out := map[string]*process.Process{}
	if spec == "" {
		return out, nil
	}
	for part := range strings.SplitSeq(spec, ",") {
		name, pidText, ok := strings.Cut(part, "=")
		pid, err := strconv.Atoi(pidText)
		if !ok || err != nil {
			return nil, fmt.Errorf("-watch wants name=pid, got %q", part)
		}
		p, err := process.NewProcess(int32(pid))
		if err != nil {
			return nil, fmt.Errorf("process %s (%d): %w", name, pid, err)
		}
		out[name] = p
	}
	return out, nil
}

// sample reads CPU time and resident memory of each process once a second.
func sample(ctx context.Context, procs map[string]*process.Process) map[string]procStats {
	type acc struct {
		first, last  float64
		firstAt      time.Time
		prev         float64
		prevAt       time.Time
		peak, rssSum float64
		rssPeak      float64
		n            int
	}
	state := map[string]*acc{}
	read := func(now time.Time) {
		for name, p := range procs {
			t, err1 := p.Times()
			m, err2 := p.MemoryInfo()
			if err1 != nil || err2 != nil {
				continue
			}
			cpu := t.User + t.System
			rss := float64(m.RSS) / (1 << 20)
			a := state[name]
			if a == nil {
				state[name] = &acc{first: cpu, last: cpu, firstAt: now, prev: cpu, prevAt: now, rssSum: rss, rssPeak: rss, n: 1}
				continue
			}
			if dt := now.Sub(a.prevAt).Seconds(); dt > 0 {
				a.peak = math.Max(a.peak, 100*(cpu-a.prev)/dt)
			}
			a.prev, a.prevAt, a.last = cpu, now, cpu
			a.rssSum += rss
			a.rssPeak = math.Max(a.rssPeak, rss)
			a.n++
		}
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	read(time.Now())
	for {
		select {
		case <-ctx.Done():
			out := map[string]procStats{}
			for name, a := range state {
				wall := a.prevAt.Sub(a.firstAt).Seconds()
				avg := 0.0
				if wall > 0 {
					avg = 100 * (a.last - a.first) / wall
				}
				out[name] = procStats{PID: procs[name].Pid, CPUAvgPct: round(avg), CPUPeakPct: round(a.peak),
					RSSAvgMiB: round(a.rssSum / float64(a.n)), RSSPeakMiB: round(a.rssPeak),
					CPUTotalSec: round(a.last - a.first), Samples: a.n}
			}
			return out
		case now := <-tick.C:
			read(now)
		}
	}
}

func percentiles(v []float64) map[string]float64 {
	if len(v) == 0 {
		return nil
	}
	slices.Sort(v)
	at := func(q float64) float64 { return round(v[min(len(v)-1, int(q*float64(len(v))))]) }
	return map[string]float64{"p50": at(0.50), "p95": at(0.95), "p99": at(0.99), "max": round(v[len(v)-1])}
}

func round(f float64) float64 { return math.Round(f*100) / 100 }

func dirSize(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

func host() map[string]string {
	h := map[string]string{"os": runtime.GOOS, "arch": runtime.GOARCH, "logical_cpus": strconv.Itoa(runtime.NumCPU()), "go": runtime.Version()}
	return h
}
