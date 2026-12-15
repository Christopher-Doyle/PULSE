package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/httpx"
	"github.com/Christopher-Doyle/PULSE/internal/ids"
	"github.com/Christopher-Doyle/PULSE/internal/liveness"
	"github.com/Christopher-Doyle/PULSE/internal/metrics"
	"github.com/Christopher-Doyle/PULSE/internal/ratelimit"
	"github.com/Christopher-Doyle/PULSE/internal/settings"
	"github.com/Christopher-Doyle/PULSE/internal/store"
)

// RegistrationTTL is how long a registration token stays valid.
const RegistrationTTL = 15 * time.Minute

// Observer is told about every stored batch (alert evaluation, live stream).
type Observer interface {
	BatchStored(ctx context.Context, dev store.Device, res store.BatchResult, prevStatus, newStatus string)
}

// Service authenticates agents and stores their batches.
type Service struct {
	st        *store.Store
	settings  *settings.Service
	now       func() time.Time
	devLimit  *ratelimit.Limiter
	regLimit  *ratelimit.Limiter // per client address
	regGlobal *ratelimit.Limiter // backstop across all addresses
	quotaFull atomic.Bool

	mu        sync.RWMutex
	defs      map[string]metrics.Definition
	observers []Observer
}

// NewService builds an ingest service.
func NewService(st *store.Store, set *settings.Service, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{
		st: st, settings: set, now: now,
		// Per device: 5 batches/s sustained, bursts of 20 (a reconnecting
		// agent drains its backlog quickly without starving others).
		devLimit: ratelimit.New(5, 20, 4096).WithClock(now),
		// Registration: 10 per minute overall.
		regLimit:  ratelimit.New(10.0/60, 10, 1024).WithClock(now),
		regGlobal: ratelimit.New(1, 30, 1).WithClock(now),
		defs:      map[string]metrics.Definition{},
	}
}

// AddObserver registers a batch observer.
func (s *Service) AddObserver(o Observer) {
	s.mu.Lock()
	s.observers = append(s.observers, o)
	s.mu.Unlock()
}

// LoadDefinitions refreshes the metric allowlist from the database.
func (s *Service) LoadDefinitions(ctx context.Context) error {
	defs, err := s.st.MetricDefinitions(ctx)
	if err != nil {
		return err
	}
	m := make(map[string]metrics.Definition, len(defs))
	for _, d := range defs {
		m[d.Name] = d
	}
	s.mu.Lock()
	s.defs = m
	s.mu.Unlock()
	return nil
}

// SetQuotaExceeded is driven by the maintenance worker.
func (s *Service) SetQuotaExceeded(v bool) { s.quotaFull.Store(v) }

// QuotaExceeded reports whether ingest is currently refused for disk quota.
func (s *Service) QuotaExceeded() bool { return s.quotaFull.Load() }

var errUnauthenticated = &httpx.Error{Status: http.StatusUnauthorized, Code: api.CodeUnauthenticated, Message: "a valid agent token is required"}

// Authenticate resolves "Bearer <token>" to its device.
func (s *Service) Authenticate(ctx context.Context, header string) (store.Device, error) {
	tok, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || !ids.WellFormedToken(tok, ids.AgentTokenPrefix) {
		return store.Device{}, errUnauthenticated
	}
	h := ids.HashToken(tok)
	dev, err := s.st.DeviceByTokenHash(ctx, h)
	if errors.Is(err, store.ErrNotFound) {
		return store.Device{}, errUnauthenticated
	}
	if err != nil {
		return store.Device{}, err
	}
	if !ids.EqualHash(dev.TokenHash, h) {
		return store.Device{}, errUnauthenticated
	}
	return dev, nil
}

// Ingest validates and stores a batch for an authenticated device.
func (s *Service) Ingest(ctx context.Context, dev store.Device, b api.IngestBatch) (api.IngestResult, error) {
	if ok, wait := s.devLimit.Allow(dev.ID); !ok {
		return api.IngestResult{}, &httpx.Error{Status: http.StatusTooManyRequests, Code: api.CodeRateLimited,
			Message: "ingest rate limit reached; back off and retry", RetryAfter: ratelimit.RetrySeconds(wait)}
	}
	if s.quotaFull.Load() {
		return api.IngestResult{}, &httpx.Error{Status: http.StatusServiceUnavailable, Code: api.CodeQuotaExceeded,
			Message: "the storage quota is reached; samples stay buffered on the agent until space is freed", RetryAfter: 30}
	}
	v, now, err := s.validate(ctx, dev, b)
	if err != nil {
		var le *LimitError
		var fe FieldErrors
		switch {
		case errors.Is(err, ErrDeviceMismatch):
			return api.IngestResult{}, &httpx.Error{Status: http.StatusForbidden, Code: api.CodeForbidden, Message: "the batch does not belong to this agent token"}
		case errors.As(err, &le):
			return api.IngestResult{}, &httpx.Error{Status: http.StatusRequestEntityTooLarge, Code: api.CodeTooLarge, Message: le.Msg}
		case errors.As(err, &fe):
			return api.IngestResult{}, &httpx.Error{Status: http.StatusUnprocessableEntity, Code: api.CodeUnprocessable, Message: "the batch contains invalid items; nothing was stored", Fields: fe}
		}
		return api.IngestResult{}, err
	}
	res, err := s.store(ctx, dev, b.BatchID, v, liveness.FromReport(b.Agent), now)
	if err != nil {
		return res, err
	}
	// Tell the agent when its settings changed, so a new or edited check
	// reaches it with the next batch instead of at its periodic refresh.
	if cfg, err := s.AgentConfig(ctx, dev); err == nil {
		res.ConfigVersion = cfg.Version
	}
	return res, nil
}

// IngestTrusted stores a batch from a server-side source (the synthetic
// demo). It skips rate limiting and the quota gate but runs full validation.
func (s *Service) IngestTrusted(ctx context.Context, dev store.Device, b api.IngestBatch) (api.IngestResult, error) {
	v, now, err := s.validate(ctx, dev, b)
	if err != nil {
		return api.IngestResult{}, err
	}
	return s.store(ctx, dev, b.BatchID, v, liveness.FromReport(b.Agent), now)
}

func (s *Service) validate(ctx context.Context, dev store.Device, b api.IngestBatch) (Validated, time.Time, error) {
	targets, err := s.st.ListTargets(ctx, dev.ID)
	if err != nil {
		return Validated{}, time.Time{}, err
	}
	tids := make(map[string]bool, len(targets))
	for _, t := range targets {
		tids[t.ID] = true
	}
	now := s.now()
	s.mu.RLock()
	defs := s.defs
	s.mu.RUnlock()
	v, err := Validate(b, Rules{DeviceID: dev.ID, Definitions: defs, TargetIDs: tids, Now: now,
		Horizon: s.settings.Get().Retention().Horizon(now)})
	return v, now, err
}

func (s *Service) store(ctx context.Context, dev store.Device, batchID string, v Validated, status string, now time.Time) (api.IngestResult, error) {
	res, err := s.st.InsertBatch(ctx, store.BatchInput{
		DeviceID: dev.ID, BatchID: batchID, Samples: v.Samples, Checks: v.Checks, Agent: v.Agent,
		ReceivedAt: now, Status: status,
	})
	if err != nil {
		return api.IngestResult{}, err
	}
	prev := liveness.Effective(dev.Status, dev.LastSeen, now, time.Duration(dev.SampleIntervalSec)*time.Second)
	s.mu.RLock()
	obs := s.observers
	s.mu.RUnlock()
	for _, o := range obs {
		o.BatchStored(ctx, dev, res, prev, status)
	}
	return api.IngestResult{Accepted: res.Accepted, Duplicates: res.Duplicates}, nil
}

// NewRegistrationToken creates a single-use token valid for RegistrationTTL.
// The plain token is returned once and never stored.
// With forDevice set, the token can only re-register that device's agent
// (pulse-agent register --replace); otherwise it can only enrol a new one.
func (s *Service) NewRegistrationToken(ctx context.Context, forDevice string) (string, store.RegistrationToken, error) {
	tok := ids.NewToken(ids.RegistrationTokenPrefix)
	now := s.now()
	rec := store.RegistrationToken{ID: ids.NewUUID(), TokenHash: ids.HashToken(tok), CreatedAt: now, ExpiresAt: now.Add(RegistrationTTL)}
	if forDevice != "" {
		rec.ForDeviceID = &forDevice
	}
	if err := s.st.CreateRegistrationToken(ctx, rec); err != nil {
		return "", rec, err
	}
	return tok, rec, nil
}

var errRegistration = &httpx.Error{Status: http.StatusUnauthorized, Code: api.CodeUnauthenticated,
	Message: "the registration token is invalid, expired or already used"}

// Register enrols an agent. The agent token is returned once.
// client is the caller's address, for rate limiting.
func (s *Service) Register(ctx context.Context, client string, req api.RegisterRequest) (api.RegisterResponse, error) {
	ok, wait := s.regLimit.Allow(client)
	if ok {
		ok, wait = s.regGlobal.Allow("all")
	}
	if !ok {
		return api.RegisterResponse{}, &httpx.Error{Status: http.StatusTooManyRequests, Code: api.CodeRateLimited,
			Message: "too many registration attempts", RetryAfter: ratelimit.RetrySeconds(wait)}
	}
	var fields []api.FieldError
	label := strings.TrimSpace(req.Label)
	if label == "" || !api.Printable(label, 64) {
		fields = append(fields, api.FieldError{Field: "label", Message: "must be 1 to 64 printable characters"})
	}
	if !api.Printable(req.Platform, 32) {
		fields = append(fields, api.FieldError{Field: "platform", Message: "must be at most 32 printable characters"})
	}
	if !api.Printable(req.AgentVersion, 32) {
		fields = append(fields, api.FieldError{Field: "agent_version", Message: "must be at most 32 printable characters"})
	}
	if req.ReplaceDeviceID != "" && !ids.IsUUID(req.ReplaceDeviceID) {
		fields = append(fields, api.FieldError{Field: "replace_device_id", Message: "must be a UUID"})
	}
	if len(fields) > 0 {
		return api.RegisterResponse{}, httpx.Validation(fields...)
	}
	if !ids.WellFormedToken(req.RegistrationToken, ids.RegistrationTokenPrefix) {
		return api.RegisterResponse{}, errRegistration
	}
	agentTok := ids.NewToken(ids.AgentTokenPrefix)
	regHash := ids.HashToken(req.RegistrationToken)
	if req.ReplaceDeviceID != "" {
		if err := s.st.ReplaceDeviceToken(ctx, regHash, req.ReplaceDeviceID, ids.HashToken(agentTok)); err != nil {
			if errors.Is(err, store.ErrTokenInvalid) {
				return api.RegisterResponse{}, errRegistration
			}
			return api.RegisterResponse{}, err
		}
		return api.RegisterResponse{DeviceID: req.ReplaceDeviceID, AgentToken: agentTok}, nil
	}
	dev := store.Device{ID: ids.NewUUID(), Label: label, TokenHash: ids.HashToken(agentTok), Platform: req.Platform,
		SampleIntervalSec: s.settings.Get().DefaultSampleIntervalSec}
	if err := s.st.RegisterDevice(ctx, regHash, dev); err != nil {
		if errors.Is(err, store.ErrTokenInvalid) {
			return api.RegisterResponse{}, errRegistration
		}
		return api.RegisterResponse{}, err
	}
	return api.RegisterResponse{DeviceID: dev.ID, AgentToken: agentTok}, nil
}

// AgentConfig returns the cadence and enabled targets for a device.
func (s *Service) AgentConfig(ctx context.Context, dev store.Device) (api.AgentConfig, error) {
	targets, err := s.st.ListTargets(ctx, dev.ID)
	if err != nil {
		return api.AgentConfig{}, err
	}
	cfg := api.AgentConfig{DeviceID: dev.ID, SampleIntervalSec: dev.SampleIntervalSec, ServerTime: s.now().UTC(), Targets: []api.ProbeTarget{}}
	for _, t := range targets {
		if t.Enabled {
			cfg.Targets = append(cfg.Targets, api.ProbeTarget{ID: t.ID, Name: t.Name, URL: t.URL, TimeoutMS: t.TimeoutMS, AllowLocal: t.AllowLocal})
		}
	}
	cfg.Version = ConfigVersion(cfg.SampleIntervalSec, cfg.Targets)
	return cfg, nil
}

// ConfigVersion is a short digest of the settings an agent acts on.
func ConfigVersion(intervalSec int, targets []api.ProbeTarget) string {
	h := sha256.New()
	fmt.Fprintf(h, "interval=%d\n", intervalSec)
	for _, t := range targets {
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%d\x00%t\n", t.ID, t.Name, t.URL, t.TimeoutMS, t.AllowLocal)
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}
