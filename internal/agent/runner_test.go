package agent

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/health"
)

// fakeSampler returns perTick samples per call with increasing sequence
// numbers, so delivery can be checked for gaps and duplicates.
type fakeSampler struct {
	mu      sync.Mutex
	perTick int
	seq     int64
	calls   []time.Time
}

func (f *fakeSampler) Collect(_ context.Context, now time.Time) ([]api.Sample, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, now)
	out := make([]api.Sample, f.perTick)
	for i := range out {
		f.seq++
		out[i] = api.Sample{Name: "cpu.utilisation", Unit: "percent", Value: 1, ObservedAt: now, Seq: f.seq}
	}
	return out, nil
}

func (f *fakeSampler) produced() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.seq
}

type fakeSender struct {
	mu       sync.Mutex
	batches  []api.IngestBatch
	fail     func(n int, b api.IngestBatch) error // n counts every attempt
	attempts int
	interval int
	targets  []api.ProbeTarget
	version  string
	configs  int
}

func (f *fakeSender) Send(_ context.Context, b api.IngestBatch) (api.IngestResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.attempts++
	if f.fail != nil {
		if err := f.fail(f.attempts, b); err != nil {
			return api.IngestResult{}, err
		}
	}
	f.batches = append(f.batches, b)
	return api.IngestResult{Accepted: len(b.Samples), ConfigVersion: f.version}, nil
}

func (f *fakeSender) Config(context.Context) (api.AgentConfig, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.configs++
	return api.AgentConfig{SampleIntervalSec: f.interval, ServerTime: time.Now(), Targets: f.targets, Version: f.version}, nil
}

func (f *fakeSender) delivered() (seqs map[int64]int, batches []api.IngestBatch) {
	f.mu.Lock()
	defer f.mu.Unlock()
	seqs = map[int64]int{}
	for _, b := range f.batches {
		for _, s := range b.Samples {
			seqs[s.Seq]++
		}
	}
	return seqs, append([]api.IngestBatch(nil), f.batches...)
}

func fastOptions() Options {
	return Options{DeviceID: "d1", Version: "test", Interval: 5 * time.Millisecond, FlushEvery: 25 * time.Millisecond,
		Backoff: Backoff{Base: 2 * time.Millisecond, Max: 10 * time.Millisecond}}
}

func runFor(t *testing.T, r *Runner, d time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	if err := r.Run(ctx); err != nil {
		t.Fatal(err)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestBatchesAreBoundedAndCarryTheAgentReport(t *testing.T) {
	sampler := &fakeSampler{perTick: 30}
	sender := &fakeSender{}
	r := NewRunner(sender, sampler, fastOptions())
	runFor(t, r, 300*time.Millisecond)
	seqs, batches := sender.delivered()
	if len(batches) < 2 {
		t.Fatalf("only %d batches", len(batches))
	}
	for _, b := range batches {
		if len(b.Samples) > api.MaxBatchSamples || b.Agent == nil || b.DeviceID != "d1" || b.BatchID == "" {
			t.Fatalf("bad batch: %d samples, report %+v", len(b.Samples), b.Agent)
		}
	}
	for seq, n := range seqs {
		if n != 1 {
			t.Fatalf("seq %d delivered %d times", seq, n)
		}
	}
	if last := batches[len(batches)-1].Agent; last.State != api.StatusHealthy {
		t.Fatalf("final reported state = %s", last.State)
	}
	if batches[0].Agent.State != api.StatusStarting {
		t.Fatalf("first reported state = %s; want starting", batches[0].Agent.State)
	}
	// In steady state nothing is left behind once a batch is accepted, so
	// the server must not read a routine flush as buffering.
	if d := batches[len(batches)-1].Agent.BufferDepth; d != 0 {
		t.Fatalf("steady-state buffer depth = %d; want 0", d)
	}
}

// The acceptance scenario, time-compressed: the server is unreachable for
// a while; sampling continues, the backlog is delivered on recovery and no
// sample is stored twice or lost.
func TestOutageIsBufferedAndRecoveredWithoutDuplicates(t *testing.T) {
	sampler := &fakeSampler{perTick: 7}
	var down atomic.Bool
	down.Store(true)
	// A response lost after the server stored the batch: the retry must
	// not create duplicates on the server, which deduplicates by sample;
	// here we check the agent re-sends the same batch ID.
	var lostID string
	sender := &fakeSender{fail: func(n int, b api.IngestBatch) error {
		if down.Load() {
			return errors.New("connection refused")
		}
		if lostID == "" && len(b.Samples) > 0 {
			lostID = b.BatchID
			return errors.New("read: connection reset")
		}
		return nil
	}}
	r := NewRunner(sender, sampler, fastOptions())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = r.Run(ctx); close(done) }()

	waitFor(t, "a backlog", func() bool { return r.Stats().Buffered > 150 })
	if st := r.Stats(); st.State != api.StatusStarting || st.SendErrors == 0 {
		t.Fatalf("during outage = %+v", st)
	}
	down.Store(false)
	waitFor(t, "the backlog to drain", func() bool { st := r.Stats(); return st.Buffered < 20 && st.State == api.StatusHealthy })
	cancel()
	<-done

	seqs, batches := sender.delivered()
	produced := sampler.produced()
	for seq := int64(1); seq <= produced; seq++ {
		if seqs[seq] > 1 {
			t.Fatalf("seq %d delivered %d times", seq, seqs[seq])
		}
	}
	missing := 0
	for seq := int64(1); seq <= produced; seq++ {
		if seqs[seq] == 0 {
			missing++
		}
	}
	// Only the samples taken after the last delivery can be missing.
	if missing > 3*7 {
		t.Fatalf("%d of %d samples never delivered", missing, produced)
	}
	if batches[0].BatchID != lostID {
		t.Fatalf("the retried batch changed ID: %s vs %s", batches[0].BatchID, lostID)
	}
	if r.Stats().Dropped != 0 {
		t.Fatalf("dropped %d with room in the buffer", r.Stats().Dropped)
	}
}

func TestALongOutageDropsTheOldestAndCountsThem(t *testing.T) {
	sampler := &fakeSampler{perTick: 10}
	var down atomic.Bool
	down.Store(true)
	sender := &fakeSender{fail: func(int, api.IngestBatch) error {
		if down.Load() {
			return errors.New("connection refused")
		}
		return nil
	}}
	o := fastOptions()
	o.BufferCapacity = 50
	r := NewRunner(sender, sampler, o)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = r.Run(ctx); close(done) }()
	waitFor(t, "overflow", func() bool { return r.Stats().Dropped >= 100 })
	if r.Stats().Buffered != 50 {
		t.Fatalf("buffered = %d; the ring must stay at capacity", r.Stats().Buffered)
	}
	down.Store(false)
	waitFor(t, "delivery", func() bool { _, b := sender.delivered(); return len(b) > 0 })
	cancel()
	<-done
	_, batches := sender.delivered()
	if first := batches[0]; first.Agent.DroppedSamples < 100 || first.Samples[0].Seq <= 100 {
		t.Fatalf("first batch after recovery: dropped %d, oldest seq %d", first.Agent.DroppedSamples, first.Samples[0].Seq)
	}
}

func TestARejectedBatchIsDroppedAndDoesNotBlockTheQueue(t *testing.T) {
	sampler := &fakeSampler{perTick: 5}
	sender := &fakeSender{fail: func(n int, _ api.IngestBatch) error {
		if n == 1 {
			return &HTTPError{Status: 422, Fields: []api.FieldError{{Field: "samples[0].observed_at", Message: "is more than 2m0s in the future"}}}
		}
		return nil
	}}
	r := NewRunner(sender, sampler, fastOptions())
	runFor(t, r, 200*time.Millisecond)
	st := r.Stats()
	if st.Rejected == 0 || st.State != api.StatusHealthy {
		t.Fatalf("stats = %+v", st)
	}
	if _, b := sender.delivered(); len(b) == 0 || b[len(b)-1].Agent.DroppedSamples != st.Rejected {
		t.Fatalf("the report must count rejected samples as dropped")
	}
}

// logLines collects log output for assertions.
type logLines struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (l *logLines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logLines) count(s string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Count(l.buf.String(), s)
}

// A clock ten minutes fast: the server refuses every batch. The agent says
// why once, at start, re-reads the server clock after the refusals rather
// than waiting for the periodic refresh, and does not repeat the warning.
func TestAFastClockIsReportedOnceAndRecheckedAfterARefusal(t *testing.T) {
	sampler := &fakeSampler{perTick: 2}
	sender := &fakeSender{fail: func(int, api.IngestBatch) error {
		return &HTTPError{Status: 422, Fields: []api.FieldError{{Field: "samples[0].observed_at", Message: "is more than 2m0s in the future"}}}
	}}
	logs := &logLines{}
	o := fastOptions()
	o.Now = func() time.Time { return time.Now().Add(10 * time.Minute) }
	o.ConfigRetry = 20 * time.Millisecond
	o.Log = slog.New(slog.NewTextHandler(logs, nil))
	r := NewRunner(sender, sampler, o)
	runFor(t, r, 300*time.Millisecond)

	if n := logs.count("clock is ahead of the server"); n != 1 {
		t.Fatalf("clock warning logged %d times; want once:\n%s", n, logs.buf.String())
	}
	sender.mu.Lock()
	configs := sender.configs
	sender.mu.Unlock()
	if configs < 3 {
		t.Fatalf("settings read %d times; a refused batch must trigger a re-read", configs)
	}
	if st := r.Stats(); st.Rejected == 0 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestASlowClockIsReportedAndItsRecoveryNoted(t *testing.T) {
	sampler := &fakeSampler{perTick: 1}
	sender := &fakeSender{}
	logs := &logLines{}
	var mu sync.Mutex
	offset := -5 * time.Minute
	o := fastOptions()
	o.Now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return time.Now().Add(offset)
	}
	o.Log = slog.New(slog.NewTextHandler(logs, nil))
	o.ConfigEvery = 30 * time.Millisecond
	r := NewRunner(sender, sampler, o)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = r.Run(ctx); close(done) }()
	waitFor(t, "the behind warning", func() bool { return logs.count("clock is behind the server") == 1 })
	mu.Lock()
	offset = 0
	mu.Unlock()
	waitFor(t, "the recovery note", func() bool { return logs.count("agrees with the server's again") == 1 })
	cancel()
	<-done
	if n := logs.count("clock is behind the server"); n != 1 {
		t.Fatalf("behind warning logged %d times; want once", n)
	}
}

func TestARevokedTokenKeepsBufferingAtTheSlowestPace(t *testing.T) {
	sampler := &fakeSampler{perTick: 7}
	sender := &fakeSender{fail: func(int, api.IngestBatch) error { return &HTTPError{Status: 401} }}
	o := fastOptions()
	o.Backoff = Backoff{Base: time.Millisecond, Max: 80 * time.Millisecond}
	r := NewRunner(sender, sampler, o)
	runFor(t, r, 250*time.Millisecond)
	sender.mu.Lock()
	attempts := sender.attempts
	sender.mu.Unlock()
	if attempts < 2 || attempts > 5 {
		t.Fatalf("%d attempts in 250 ms with an 80 ms back-off on 401; want 2 to 5", attempts)
	}
	if r.Stats().Buffered == 0 {
		t.Fatal("samples must stay buffered")
	}
}

func TestTheServerSetsTheSampleInterval(t *testing.T) {
	sampler := &fakeSampler{perTick: 1}
	sender := &fakeSender{interval: 1} // one second
	o := fastOptions()
	o.Interval = time.Hour // only the immediate first reading would happen
	r := NewRunner(sender, sampler, o)
	runFor(t, r, 2300*time.Millisecond)
	sampler.mu.Lock()
	n := len(sampler.calls)
	sampler.mu.Unlock()
	if n < 2 || n > 4 {
		t.Fatalf("%d readings in 2.3 s at the server's 1 s interval", n)
	}
}

func TestStateMachine(t *testing.T) {
	cases := []struct {
		everOK, lastOK bool
		backlog        int
		want           string
	}{
		{false, false, 0, api.StatusStarting},
		{true, true, 10, api.StatusHealthy},
		{true, false, 10, api.StatusDegraded},
		{true, true, 101, api.StatusDegraded}, // still draining a backlog
	}
	for _, c := range cases {
		if got := stateFor(c.everOK, c.lastOK, c.backlog, 100); got != c.want {
			t.Errorf("%+v → %s", c, got)
		}
	}
}

func TestBatchesWaitForFullSizeOrTheFlushInterval(t *testing.T) {
	sampler := &fakeSampler{perTick: 7}
	sender := &fakeSender{}
	o := fastOptions()
	o.Interval = 10 * time.Millisecond
	o.FlushEvery = time.Hour // only full batches may go
	r := NewRunner(sender, sampler, o)
	runFor(t, r, 400*time.Millisecond)
	_, batches := sender.delivered()
	if len(batches) == 0 {
		t.Fatal("no full batch was sent")
	}
	// Every batch but the shutdown flush is exactly full.
	for _, b := range batches[:len(batches)-1] {
		if len(b.Samples) != api.MaxBatchSamples {
			t.Fatalf("a %d-sample batch went before the flush interval", len(b.Samples))
		}
	}
}

// Regression: with a full batch buffered, the sampler signals the sender on
// every reading. Those signals must not keep restarting a back-off that is
// longer than the sampling period, or the agent never retries.
func TestRetriesHappenWhileTheBacklogKeepsGrowing(t *testing.T) {
	sampler := &fakeSampler{perTick: 50}
	var down atomic.Bool
	down.Store(true)
	sender := &fakeSender{fail: func(int, api.IngestBatch) error {
		if down.Load() {
			return errors.New("connection refused")
		}
		return nil
	}}
	o := fastOptions()
	o.Interval = 5 * time.Millisecond
	o.Backoff = Backoff{Base: 40 * time.Millisecond, Max: 40 * time.Millisecond} // 20-40 ms, longer than the interval
	r := NewRunner(sender, sampler, o)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = r.Run(ctx); close(done) }()
	waitFor(t, "several failed retries", func() bool { return r.Stats().SendErrors >= 4 })
	down.Store(false)
	waitFor(t, "recovery", func() bool { return r.Stats().State == api.StatusHealthy })
	cancel()
	<-done
}

type fakeProber struct {
	mu    sync.Mutex
	urls  []string
	local map[string]bool // URL → AllowLocal of its latest probe
}

func (f *fakeProber) Probe(_ context.Context, t health.Target) health.Result {
	f.mu.Lock()
	f.urls = append(f.urls, t.URL)
	if f.local == nil {
		f.local = map[string]bool{}
	}
	f.local[t.URL] = t.AllowLocal
	f.mu.Unlock()
	code, lat := 200, 12*time.Millisecond
	return health.Result{Success: true, StatusCode: &code, Latency: &lat}
}

func TestServiceChecksRideAlongWithSamples(t *testing.T) {
	sender := &fakeSender{targets: []api.ProbeTarget{
		{ID: "t1", Name: "web", URL: "http://192.0.2.10/health", TimeoutMS: 500},
		{ID: "t2", Name: "api", URL: "http://192.0.2.11/ready", TimeoutMS: 500},
	}}
	prober := &fakeProber{}
	o := fastOptions()
	o.Prober, o.Allowlist, o.ProbeEvery = prober, NewAllowlist(filepath.Join(t.TempDir(), "none.txt")), 20*time.Millisecond
	r := NewRunner(sender, &fakeSampler{perTick: 2}, o)
	runFor(t, r, 250*time.Millisecond)
	_, batches := sender.delivered()
	var results []api.HealthCheckResult
	for _, b := range batches {
		results = append(results, b.HealthChecks...)
	}
	if len(results) < 4 {
		t.Fatalf("only %d check results delivered", len(results))
	}
	seen := map[string]bool{}
	for i, c := range results {
		seen[c.TargetID] = true
		if !c.Success || *c.StatusCode != 200 || *c.LatencyMS != 12 || c.ObservedAt.IsZero() {
			t.Fatalf("result %+v", c)
		}
		if i > 0 && c.Seq <= results[i-1].Seq {
			t.Fatalf("check sequence not increasing at %d", i)
		}
	}
	if !seen["t1"] || !seen["t2"] {
		t.Fatalf("targets probed: %v", seen)
	}
}

// A target deleted on the dashboard makes the server refuse results for
// it. Those results are dropped; the samples in the same batch are not.
func TestResultsForADeletedTargetDoNotCostSamples(t *testing.T) {
	sampler := &fakeSampler{perTick: 3}
	sender := &fakeSender{targets: []api.ProbeTarget{{ID: "gone", Name: "old", URL: "http://192.0.2.10/", TimeoutMS: 500}}}
	sender.fail = func(_ int, b api.IngestBatch) error {
		if len(b.HealthChecks) > 0 {
			return &HTTPError{Status: 422, Fields: []api.FieldError{{Field: "health_checks[0].target_id", Message: "is not a target assigned to this device"}}}
		}
		return nil
	}
	o := fastOptions()
	o.Prober, o.Allowlist, o.ProbeEvery = &fakeProber{}, NewAllowlist(filepath.Join(t.TempDir(), "none.txt")), 15*time.Millisecond
	r := NewRunner(sender, sampler, o)
	runFor(t, r, 300*time.Millisecond)
	seqs, _ := sender.delivered()
	produced := sampler.produced()
	missing := 0
	for seq := int64(1); seq <= produced; seq++ {
		if seqs[seq] == 0 {
			missing++
		}
	}
	if missing > 3*3 || r.Stats().Rejected != 0 {
		t.Fatalf("%d of %d samples lost, %d rejected", missing, produced, r.Stats().Rejected)
	}
}

// The same refusal during the final flush on shutdown must not leave the
// samples behind. With a long flush interval only full batches go out while
// running, so the shutdown flush carries the rest together with results for
// the deleted target.
func TestShutdownFlushSurvivesRefusedCheckResults(t *testing.T) {
	sampler := &fakeSampler{perTick: 3}
	sender := &fakeSender{targets: []api.ProbeTarget{{ID: "gone", Name: "old", URL: "http://192.0.2.10/", TimeoutMS: 500}}}
	sender.fail = func(_ int, b api.IngestBatch) error {
		if len(b.HealthChecks) > 0 {
			return &HTTPError{Status: 422, Fields: []api.FieldError{{Field: "health_checks[0].target_id", Message: "is not a target assigned to this device"}}}
		}
		return nil
	}
	o := fastOptions()
	o.FlushEvery = time.Hour
	o.Prober, o.Allowlist, o.ProbeEvery = &fakeProber{}, NewAllowlist(filepath.Join(t.TempDir(), "none.txt")), 15*time.Millisecond
	r := NewRunner(sender, sampler, o)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = r.Run(ctx); close(done) }()
	// One full batch delivered (so the server is known to be reachable),
	// then some more samples and check results buffered.
	waitFor(t, "a full batch", func() bool { _, b := sender.delivered(); return len(b) > 0 })
	waitFor(t, "a partial backlog", func() bool { return r.Stats().Buffered >= 30 && r.checks.Len() > 0 })
	cancel()
	<-done
	seqs, _ := sender.delivered()
	produced := sampler.produced()
	for seq := int64(1); seq <= produced; seq++ {
		if seqs[seq] != 1 {
			t.Fatalf("sample %d delivered %d times (of %d produced)", seq, seqs[seq], produced)
		}
	}
}

// A target may reach a loopback or private address only when the owner
// allowed it on the server and this machine's allowlist marks it local.
func TestLocalAddressesNeedBothTheServerAndTheAllowlist(t *testing.T) {
	dir := t.TempDir()
	list := filepath.Join(dir, "allowlist.txt")
	if err := os.WriteFile(list, []byte("local http://127.0.0.1:9000/a\nhttp://127.0.0.1:9000/b\nlocal http://127.0.0.1:9000/c\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sender := &fakeSender{targets: []api.ProbeTarget{
		{ID: "a", URL: "http://127.0.0.1:9000/a", TimeoutMS: 500, AllowLocal: true},  // both: local
		{ID: "b", URL: "http://127.0.0.1:9000/b", TimeoutMS: 500, AllowLocal: true},  // server only
		{ID: "c", URL: "http://127.0.0.1:9000/c", TimeoutMS: 500, AllowLocal: false}, // agent only
	}}
	prober := &fakeProber{}
	o := fastOptions()
	o.Prober, o.Allowlist, o.ProbeEvery = prober, NewAllowlist(list), 15*time.Millisecond
	runFor(t, NewRunner(sender, &fakeSampler{perTick: 1}, o), 150*time.Millisecond)
	prober.mu.Lock()
	defer prober.mu.Unlock()
	want := map[string]bool{"http://127.0.0.1:9000/a": true, "http://127.0.0.1:9000/b": false, "http://127.0.0.1:9000/c": false}
	for u, w := range want {
		got, probed := prober.local[u]
		if !probed || got != w {
			t.Errorf("%s: probed %v, allow local %v; want %v", u, probed, got, w)
		}
	}
}

func TestAllowlistFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "allowlist.txt")
	a := NewAllowlist(path)
	if _, err := a.Refresh(); err != nil || a.Len() != 0 {
		t.Fatalf("missing file: len %d, %v", a.Len(), err)
	}
	content := "# services on this machine\n\nHTTP://LocalHost:8080/health\nhttps://example.com:443\nftp://nope\n  http://192.168.1.5/ready?x=1  \n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	problems, err := a.Refresh()
	if err != nil || len(problems) != 1 || !strings.Contains(problems[0], "line 5") {
		t.Fatalf("problems = %v, %v", problems, err)
	}
	for _, u := range []string{"http://localhost:8080/health", "https://example.com/", "http://192.168.1.5/ready?x=1"} {
		if !a.Allowed(u) {
			t.Errorf("%s not allowed", u)
		}
	}
	if a.Allowed("http://localhost:8080/other") {
		t.Error("only exact URLs are allowed")
	}
	if a.AllowsLocal("http://localhost:8080/health") {
		t.Error("a line without the local marker allows local addresses")
	}
	// Edits are picked up without a restart.
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(path, []byte("local   HTTP://LocalHost:8080/other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Refresh(); err != nil || a.Len() != 1 || !a.Allowed("http://localhost:8080/other") || a.Allowed("https://example.com/") {
		t.Fatalf("after edit: len %d", a.Len())
	}
	if !a.AllowsLocal("http://LOCALHOST:8080/other") {
		t.Error("the local marker was not honoured")
	}
	if p := AllowlistPath(filepath.Join("x", "agent.json")); p != filepath.Join("x", "allowlist.txt") {
		t.Fatalf("default path = %s", p)
	}
}

// A check added on the dashboard reaches the agent with the next batch,
// not at the periodic settings refresh.
func TestChangedSettingsAreFetchedAfterTheNextBatch(t *testing.T) {
	sender := &fakeSender{version: "v1"}
	prober := &fakeProber{}
	o := fastOptions()
	o.ConfigEvery, o.ConfigRetry = time.Hour, time.Millisecond
	o.Prober, o.Allowlist, o.ProbeEvery = prober, NewAllowlist(filepath.Join(t.TempDir(), "none.txt")), 10*time.Millisecond
	r := NewRunner(sender, &fakeSampler{perTick: 1}, o)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	waitFor(t, "a first delivery", func() bool { _, b := sender.delivered(); return len(b) > 0 })
	sender.mu.Lock()
	steady := sender.configs
	sender.targets = []api.ProbeTarget{{ID: "t9", Name: "new", URL: "http://192.0.2.9/", TimeoutMS: 500}}
	sender.version = "v2"
	sender.mu.Unlock()
	waitFor(t, "the new target probed", func() bool {
		prober.mu.Lock()
		defer prober.mu.Unlock()
		return len(prober.urls) > 0
	})
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	sender.mu.Lock()
	defer sender.mu.Unlock()
	if steady != 1 || sender.configs < 2 || sender.configs > 3 {
		t.Fatalf("settings read %d times before the change, %d in all; want 1, then one more", steady, sender.configs)
	}
}
