package agent

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/buffer"
	"github.com/Christopher-Doyle/PULSE/internal/health"
	"github.com/Christopher-Doyle/PULSE/internal/ids"
)

// Sender delivers batches and reads the agent's settings; Client
// implements it.
type Sender interface {
	Send(ctx context.Context, b api.IngestBatch) (api.IngestResult, error)
	Config(ctx context.Context) (api.AgentConfig, error)
}

// Sampler reads the host once; collector.Collector implements it.
type Sampler interface {
	Collect(ctx context.Context, now time.Time) ([]api.Sample, error)
}

// Prober runs one HTTP health probe; health.Prober implements it.
type Prober interface {
	Probe(ctx context.Context, t health.Target) health.Result
}

// Options tune the runner. Zero values take the specified defaults.
type Options struct {
	DeviceID string
	Version  string
	// Interval is the sampling period until the server's setting arrives.
	Interval time.Duration
	// BatchSize and FlushEvery: a batch is sent at BatchSize samples or
	// FlushEvery after the last delivery, whichever comes first.
	BatchSize  int
	FlushEvery time.Duration
	// BufferCapacity bounds the in-memory queue in samples.
	BufferCapacity int
	// ConfigEvery is how often the server's settings are re-read even when
	// unchanged; ConfigRetry is the shortest gap between reads when the
	// server reports a change.
	ConfigEvery time.Duration
	ConfigRetry time.Duration
	// Prober and Allowlist enable service checks; without them no target
	// is ever probed.
	Prober    Prober
	Allowlist *Allowlist
	// ProbeEvery is the service-check period.
	ProbeEvery time.Duration
	// CheckCapacity bounds queued check results.
	CheckCapacity int
	Backoff       Backoff
	Log           *slog.Logger
	Now           func() time.Time
	Rand          func() float64
}

func (o *Options) defaults() {
	if o.Interval <= 0 {
		o.Interval = 5 * time.Second
	}
	if o.BatchSize <= 0 || o.BatchSize > api.MaxBatchSamples {
		o.BatchSize = api.MaxBatchSamples
	}
	if o.FlushEvery <= 0 {
		o.FlushEvery = 10 * time.Second
	}
	if o.BufferCapacity <= 0 {
		o.BufferCapacity = buffer.DefaultCapacity
	}
	if o.ConfigEvery <= 0 {
		o.ConfigEvery = 5 * time.Minute
	}
	if o.ConfigRetry <= 0 {
		o.ConfigRetry = 5 * time.Second
	}
	if o.ProbeEvery <= 0 {
		o.ProbeEvery = api.ProbeInterval
	}
	if o.CheckCapacity <= 0 {
		o.CheckCapacity = 500
	}
	if o.Backoff == (Backoff{}) {
		o.Backoff = DefaultBackoff
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Rand == nil {
		o.Rand = rand.Float64
	}
}

// Runner samples on a fixed cadence and delivers what it buffers. Sampling
// and delivery run separately, so a slow or absent server never delays a
// reading; the ring buffer absorbs the difference (PU-N02).
type Runner struct {
	o      Options
	send   Sender
	sample Sampler
	buf    *buffer.Ring[api.Sample]
	checks *buffer.Ring[api.HealthCheckResult]

	kick     chan struct{}      // the buffer reached a full batch
	interval chan time.Duration // the server changed the sampling period

	mu         sync.Mutex
	started    time.Time
	everOK     bool
	lastOK     bool
	sendErrors int64
	rejected   int64
	state      string
	targets    []api.ProbeTarget
	checkSeq   int64
	cfgVersion string // of the settings last applied
	cfgStale   bool   // the server reported a different version
	skewed     bool   // the last clock comparison was out of tolerance
}

// NewRunner returns a runner; call Run to start it.
func NewRunner(send Sender, sample Sampler, o Options) *Runner {
	o.defaults()
	return &Runner{o: o, send: send, sample: sample, buf: buffer.New[api.Sample](o.BufferCapacity),
		checks: buffer.New[api.HealthCheckResult](o.CheckCapacity),
		kick:   make(chan struct{}, 1), interval: make(chan time.Duration, 1), state: api.StatusStarting}
}

// stateFor is the agent state machine: starting until the first delivery,
// then healthy, or degraded while deliveries fail or a backlog drains.
func stateFor(everOK, lastOK bool, backlog, batch int) string {
	switch {
	case !everOK:
		return api.StatusStarting
	case !lastOK || backlog > batch:
		return api.StatusDegraded
	default:
		return api.StatusHealthy
	}
}

// Stats is a snapshot of the runner's counters.
type Stats struct {
	State      string
	Buffered   int
	Dropped    int64 // lost to buffer overflow
	Rejected   int64 // refused by the server as invalid
	SendErrors int64
}

// Stats returns the current counters.
func (r *Runner) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return Stats{State: r.state, Buffered: r.buf.Len(), Dropped: r.buf.Dropped(), Rejected: r.rejected, SendErrors: r.sendErrors}
}

// report describes the agent for a batch carrying sending samples. The
// buffer depth is what stays queued once this batch is accepted.
func (r *Runner) report(sending int) *api.AgentReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	return &api.AgentReport{Version: r.o.Version, State: r.state, BufferDepth: max(0, r.buf.Len()-sending),
		DroppedSamples: r.buf.Dropped() + r.rejected, SendErrors: r.sendErrors, StartedAt: r.started}
}

// outcome records a delivery attempt and logs state changes.
func (r *Runner) outcome(ok bool, rejected int) {
	r.mu.Lock()
	if ok {
		r.everOK, r.lastOK = true, true
	} else {
		r.lastOK = false
		r.sendErrors++
	}
	r.rejected += int64(rejected)
	prev := r.state
	r.state = stateFor(r.everOK, r.lastOK, r.buf.Len(), r.o.BatchSize)
	next, buffered, dropped := r.state, r.buf.Len(), r.buf.Dropped()
	r.mu.Unlock()
	if next != prev {
		r.o.Log.Info("agent state changed", "from", prev, "to", next, "buffered", buffered, "dropped", dropped)
	}
}

// Run samples and delivers until ctx ends, then tries one last delivery.
func (r *Runner) Run(ctx context.Context) error {
	r.mu.Lock()
	r.started = r.o.Now().UTC()
	r.mu.Unlock()
	r.applyConfig(ctx)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		r.sendLoop(ctx)
	}()
	if r.o.Prober != nil && r.o.Allowlist != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.probeLoop(ctx)
		}()
	}
	r.sampleLoop(ctx)
	wg.Wait()

	// Best effort on shutdown, only if the server was reachable.
	r.mu.Lock()
	reachable := r.lastOK
	r.mu.Unlock()
	if reachable && r.buf.Len() > 0 {
		final, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		for (r.buf.Len() > 0 || r.checks.Len() > 0) && final.Err() == nil {
			// Not done without an error: the server dropped this batch's
			// service-check results only, and the samples go again at once.
			if done, err := r.deliver(final, newBatch()); !done && err != nil {
				break
			}
		}
	}
	st := r.Stats()
	r.o.Log.Info("agent stopped", "buffered_unsent", st.Buffered, "dropped", st.Dropped, "rejected", st.Rejected)
	return nil
}

func (r *Runner) sampleLoop(ctx context.Context) {
	period := r.o.Interval
	t := time.NewTicker(period)
	defer t.Stop()
	var lastErr string
	collect := func() {
		samples, err := r.sample.Collect(ctx, r.o.Now())
		if err != nil && err.Error() != lastErr {
			r.o.Log.Warn("some readings are unavailable", "err", err)
		}
		lastErr = ""
		if err != nil {
			lastErr = err.Error()
		}
		before := r.buf.Dropped()
		if dropped := r.buf.Push(samples...); dropped > 0 && before == 0 {
			r.o.Log.Warn("buffer full: dropping the oldest samples", "capacity", r.buf.Cap())
		}
		if r.buf.Len() >= r.o.BatchSize {
			select {
			case r.kick <- struct{}{}:
			default:
			}
		}
	}
	collect() // the CPU warm-up reading, taken at once
	for {
		select {
		case <-ctx.Done():
			return
		case d := <-r.interval:
			if d != period {
				r.o.Log.Info("sample interval changed by the server", "from", period, "to", d)
				period = d
				t.Reset(d)
			}
		case <-t.C:
			collect()
		}
	}
}

type batch struct {
	id            string
	start, cstart int64
	n, cn         int
}

func newBatch() *batch { return &batch{start: -1} }

// onlyCheckFields reports whether every field error concerns a health
// check, for example a result for a target deleted meanwhile.
func onlyCheckFields(fields []api.FieldError) bool {
	if len(fields) == 0 {
		return false
	}
	for _, f := range fields {
		if !strings.HasPrefix(f.Field, "health_checks[") {
			return false
		}
	}
	return true
}

// deliver sends the oldest samples and check results (or a heartbeat if
// there are none). It returns true when the server accepted or
// definitively refused them, and otherwise the error to retry on; false
// with a nil error asks for an immediate resend. A retried batch keeps its
// batch ID; the server also deduplicates, so a delivery whose response was
// lost is never stored twice.
func (r *Runner) deliver(ctx context.Context, b *batch) (bool, error) {
	samples, start := r.buf.Peek(r.o.BatchSize)
	checks, cstart := r.checks.Peek(api.MaxBatchHealthChecks)
	if start != b.start || len(samples) != b.n || cstart != b.cstart || len(checks) != b.cn {
		*b = batch{id: ids.NewUUID(), start: start, n: len(samples), cstart: cstart, cn: len(checks)}
	}
	sendCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := r.send.Send(sendCtx, api.IngestBatch{DeviceID: r.o.DeviceID, BatchID: b.id, Agent: r.report(len(samples)),
		Samples: samples, HealthChecks: checks})
	if err == nil {
		if res.ConfigVersion != "" {
			r.mu.Lock()
			r.cfgStale = res.ConfigVersion != r.cfgVersion
			r.mu.Unlock()
		}
		r.buf.Commit(start, len(samples))
		r.checks.Commit(cstart, len(checks))
		r.outcome(true, 0)
		return true, nil
	}
	var he *HTTPError
	if Classify(err) == Reject && errors.As(err, &he) && len(checks) > 0 && onlyCheckFields(he.Fields) {
		// Typically results for a target deleted since they were taken:
		// drop those, keep the samples and resend at once.
		r.checks.Commit(cstart, len(checks))
		r.o.Log.Info("the server refused some service-check results; they were dropped",
			"results", len(checks), "first_problem", he.Fields[0].Field+" "+he.Fields[0].Message)
		return false, nil
	}
	if Classify(err) == Reject {
		r.checks.Commit(cstart, len(checks))
		r.buf.Commit(start, len(samples))
		r.outcome(true, len(samples))
		attrs := []any{"samples", len(samples), "err", err}
		if he != nil && len(he.Fields) > 0 {
			attrs = append(attrs, "first_problem", he.Fields[0].Field+" "+he.Fields[0].Message)
		}
		r.o.Log.Warn("the server refused a batch as invalid; it was dropped", attrs...)
		// A wrong clock is the usual cause of a whole batch being refused:
		// read the server's settings (and clock) again before the next one.
		r.mu.Lock()
		r.cfgStale = true
		r.mu.Unlock()
		return true, nil
	}
	r.outcome(false, 0)
	return false, err
}

// applyConfig reads the server's settings: the sampling period, and the
// server clock to warn about skew that would get samples refused.
func (r *Runner) applyConfig(ctx context.Context) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cfg, err := r.send.Config(cctx)
	if err != nil {
		r.o.Log.Warn("could not read the agent settings; keeping the current sample interval", "err", err)
		return
	}
	if !cfg.ServerTime.IsZero() {
		// Warn when the clocks drift apart and when they agree again, not
		// on every read.
		ahead := r.o.Now().Sub(cfg.ServerTime)
		skewed := ahead > clockTolerance || ahead < -clockTolerance
		switch {
		case skewed && !r.skewed && ahead > 0:
			r.o.Log.Warn("this computer's clock is ahead of the server's; samples more than 2 minutes ahead are refused. Correct the clock on this computer or the server",
				"ahead_by", ahead.Round(time.Second))
		case skewed && !r.skewed:
			r.o.Log.Warn("this computer's clock is behind the server's; the dashboard will show this device's samples as late or stale. Correct the clock on this computer or the server",
				"behind_by", (-ahead).Round(time.Second))
		case !skewed && r.skewed:
			r.o.Log.Info("this computer's clock agrees with the server's again")
		}
		r.skewed = skewed
	}
	r.mu.Lock()
	r.targets = cfg.Targets
	r.cfgVersion, r.cfgStale = cfg.Version, false
	r.mu.Unlock()
	if s := cfg.SampleIntervalSec; s >= 1 && s <= 3600 {
		select { // keep only the latest value
		case <-r.interval:
		default:
		}
		r.interval <- time.Duration(s) * time.Second
	}
}

// clockTolerance is how far the agent's clock may differ from the server's
// before the agent warns. The server refuses samples more than
// api.MaxFutureSkew ahead.
const clockTolerance = 30 * time.Second

func (r *Runner) sendLoop(ctx context.Context) {
	b := newBatch()
	lastFlush := r.o.Now()
	lastConfig := r.o.Now()
	attempt := 0
	// retryAt is fixed once per failure, so the sampler's kicks during a
	// back-off cannot keep postponing the retry.
	var retryAt time.Time
	for {
		var wait time.Duration
		switch {
		case attempt > 0:
			wait = retryAt.Sub(r.o.Now())
		case r.buf.Len() >= r.o.BatchSize:
			wait = 0
		default:
			wait = lastFlush.Add(r.o.FlushEvery).Sub(r.o.Now())
		}
		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-r.kick:
				timer.Stop()
				if attempt > 0 {
					continue // still backing off; the kick only matters when healthy
				}
			case <-timer.C:
			}
		}
		if ctx.Err() != nil {
			return
		}
		// A stale kick can wake the loop early; send only when a batch is
		// due: a full batch, the flush interval, or a retry.
		if attempt == 0 && r.buf.Len() < r.o.BatchSize && r.o.Now().Before(lastFlush.Add(r.o.FlushEvery)) {
			continue
		}
		lastFlush = r.o.Now()
		done, err := r.deliver(ctx, b)
		if !done && err == nil {
			continue // part of the batch was dropped; resend the rest now
		}
		if done {
			if attempt > 0 {
				r.o.Log.Info("delivery resumed", "after_attempts", attempt, "buffered", r.buf.Len())
			}
			attempt = 0
			r.mu.Lock()
			stale := r.cfgStale
			r.mu.Unlock()
			// Refetch when the server says the settings changed (at most
			// every few seconds, in case fetching fails), and periodically.
			since := r.o.Now().Sub(lastConfig)
			if (stale && since >= r.o.ConfigRetry) || since >= r.o.ConfigEvery {
				lastConfig = r.o.Now()
				r.applyConfig(ctx)
			}
			continue
		}
		attempt++
		var retryAfter time.Duration
		var he *HTTPError
		if errors.As(err, &he) {
			retryAfter = he.RetryAfter
		}
		delay := r.o.Backoff.Delay(attempt, retryAfter, r.o.Rand)
		if Classify(err) == Unauthorized {
			delay = max(r.o.Backoff.Max, retryAfter)
		}
		retryAt = r.o.Now().Add(delay)
		switch {
		case ctx.Err() != nil:
			return
		case Classify(err) == Unauthorized && attempt == 1:
			r.o.Log.Error("the server rejected this agent's token; samples stay buffered. Register again with: pulse-agent register --replace --server <url> --token <registration token>", "err", err)
		case attempt == 1 || attempt%10 == 0:
			r.o.Log.Warn("delivery failed; samples stay buffered", "attempt", attempt, "buffered", r.buf.Len(), "err", err)
		}
	}
}

// probeLoop runs the server's service checks on a fixed period. Only
// targets on the local allowlist are probed; the others are reported as
// not_allowlisted so the dashboard can say why they have no data.
func (r *Runner) probeLoop(ctx context.Context) {
	t := time.NewTicker(r.o.ProbeEvery)
	defer t.Stop()
	last := map[string]string{} // target ID → last outcome, to log changes only
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		problems, err := r.o.Allowlist.Refresh()
		if err != nil {
			r.o.Log.Warn("cannot read the probe allowlist", "path", r.o.Allowlist.Path(), "err", err)
		}
		for _, p := range problems {
			r.o.Log.Warn("ignored an allowlist entry", "path", r.o.Allowlist.Path(), "entry", p)
		}
		r.mu.Lock()
		targets := append([]api.ProbeTarget(nil), r.targets...)
		r.mu.Unlock()
		results := make([]api.HealthCheckResult, len(targets))
		var wg sync.WaitGroup
		sem := make(chan struct{}, 4) // at most four probes at once
		for i, tg := range targets {
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				at := r.o.Now().UTC().Truncate(time.Millisecond)
				// Local addresses need the owner's setting and the local
				// marker in this machine's allowlist.
				local := tg.AllowLocal && r.o.Allowlist.AllowsLocal(tg.URL)
				res := r.o.Prober.Probe(ctx, health.Target{URL: tg.URL, Timeout: time.Duration(tg.TimeoutMS) * time.Millisecond, AllowLocal: local})
				out := api.HealthCheckResult{TargetID: tg.ID, ObservedAt: at, Success: res.Success, StatusCode: res.StatusCode, Error: res.Error}
				if res.Latency != nil {
					ms := res.Latency.Milliseconds()
					out.LatencyMS = &ms
				}
				results[i] = out
			}()
		}
		wg.Wait()
		if ctx.Err() != nil {
			return
		}
		r.mu.Lock()
		for i := range results {
			r.checkSeq++
			results[i].Seq = r.checkSeq
		}
		r.mu.Unlock()
		r.checks.Push(results...)
		for i, res := range results {
			outcome := "ok"
			if !res.Success {
				outcome = res.Error
			}
			if last[res.TargetID] != outcome {
				r.o.Log.Info("service check", "target", targets[i].Name, "url", targets[i].URL, "result", outcome)
				if outcome == health.ErrNotAllowlisted {
					r.o.Log.Info("to probe this target, add its URL to the allowlist", "path", r.o.Allowlist.Path(), "url", targets[i].URL)
				}
				last[res.TargetID] = outcome
			}
		}
	}
}
