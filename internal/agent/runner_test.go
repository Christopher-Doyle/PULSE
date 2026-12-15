package agent

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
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
	return api.IngestResult{Accepted: len(b.Samples)}, nil
}

func (f *fakeSender) Config(context.Context) (api.AgentConfig, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return api.AgentConfig{SampleIntervalSec: f.interval, ServerTime: time.Now()}, nil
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
