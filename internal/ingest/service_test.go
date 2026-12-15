package ingest

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/httpx"
	"github.com/Christopher-Doyle/PULSE/internal/settings"
	"github.com/Christopher-Doyle/PULSE/internal/store"
	"github.com/Christopher-Doyle/PULSE/internal/testutil"
)

type recorder struct{ calls []store.BatchResult }

func (r *recorder) BatchStored(_ context.Context, _ store.Device, res store.BatchResult, _, _ string) {
	r.calls = append(r.calls, res)
}

type env struct {
	svc *Service
	st  *store.Store
	now *time.Time
	obs *recorder
}

func newEnv(t *testing.T) *env {
	t.Helper()
	now := fixtureNow
	clock := func() time.Time { return now }
	st, err := store.Open(filepath.Join(testutil.TempDir(t), "i.db"), store.Options{Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	if _, err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	set := settings.New(st, settings.Values{RetentionRawHours: 24, RetentionMinuteDays: 7, RetentionHourDays: 30, DiskQuotaMB: 64, DefaultSampleIntervalSec: 5})
	svc := NewService(st, set, clock)
	if err := svc.LoadDefinitions(ctx); err != nil {
		t.Fatal(err)
	}
	obs := &recorder{}
	svc.AddObserver(obs)
	return &env{svc: svc, st: st, now: &now, obs: obs}
}

// registerDevice enrols a device through the registration flow.
func (e *env) registerDevice(t *testing.T) (store.Device, string) {
	t.Helper()
	ctx := context.Background()
	tok, _, err := e.svc.NewRegistrationToken(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := e.svc.Register(ctx, "192.0.2.1", api.RegisterRequest{RegistrationToken: tok, Label: "workstation", Platform: "windows", AgentVersion: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	dev, err := e.svc.Authenticate(ctx, "Bearer "+resp.AgentToken)
	if err != nil {
		t.Fatal(err)
	}
	return dev, resp.AgentToken
}

// fixtureFor loads a fixture batch addressed to dev.
func fixtureFor(t *testing.T, name string, dev store.Device) api.IngestBatch {
	b := loadFixture(t, name)
	b.DeviceID = dev.ID
	return b
}

func httpStatus(err error) int {
	var he *httpx.Error
	if errors.As(err, &he) {
		return he.Status
	}
	return 0
}

func TestIngestFixturesEndToEnd(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	dev, _ := e.registerDevice(t)

	res, err := e.svc.Ingest(ctx, dev, fixtureFor(t, "valid", dev))
	if err != nil || res.Accepted != 6 || res.Duplicates != 0 {
		t.Fatalf("valid: %+v %v", res, err)
	}
	res, err = e.svc.Ingest(ctx, dev, fixtureFor(t, "duplicate", dev))
	if err != nil || res.Accepted != 0 || res.Duplicates != 6 {
		t.Fatalf("duplicate: %+v %v", res, err)
	}
	for name, want := range map[string]int{"future_dated": 422, "oversized": 413, "bad_metric_name": 422} {
		if _, err := e.svc.Ingest(ctx, dev, fixtureFor(t, name, dev)); httpStatus(err) != want {
			t.Errorf("%s: status %d (%v), want %d", name, httpStatus(err), err, want)
		}
	}
	if len(e.obs.calls) != 2 || len(e.obs.calls[1].NewSamples) != 0 {
		t.Fatalf("observer calls = %+v", e.obs.calls)
	}
	got, _ := e.st.GetDevice(ctx, dev.ID)
	if got.Status != api.StatusHealthy || got.LastSeen == nil {
		t.Fatalf("device after ingest = %+v", got)
	}
}

func TestAuthenticateRejectsBadTokens(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	_, tok := e.registerDevice(t)
	for _, h := range []string{"", "Bearer", "Basic " + tok, "Bearer " + tok + "x", "Bearer pulse_at_" + "A" + tok[10:], tok} {
		if _, err := e.svc.Authenticate(ctx, h); httpStatus(err) != http.StatusUnauthorized {
			t.Errorf("header %q: %v", h, err)
		}
	}
}

func TestBatchForAnotherDeviceForbidden(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	dev, _ := e.registerDevice(t)
	b := loadFixture(t, "valid") // addressed to a different device
	if _, err := e.svc.Ingest(ctx, dev, b); httpStatus(err) != http.StatusForbidden {
		t.Fatalf("err = %v", err)
	}
}

func TestRegistrationTokenSingleUseAndRotation(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	tok, _, _ := e.svc.NewRegistrationToken(ctx, "")
	first, err := e.svc.Register(ctx, "192.0.2.1", api.RegisterRequest{RegistrationToken: tok, Label: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Register(ctx, "192.0.2.1", api.RegisterRequest{RegistrationToken: tok, Label: "b"}); httpStatus(err) != http.StatusUnauthorized {
		t.Fatalf("reuse = %v", err)
	}
	// Rotation needs a token the owner bound to this device. An unbound
	// token, or one bound to another device, cannot take the device over,
	// and is not used up by trying.
	other, err := e.svc.Register(ctx, "192.0.2.1", api.RegisterRequest{RegistrationToken: mustToken(t, e, ""), Label: "other"})
	if err != nil {
		t.Fatal(err)
	}
	unbound := mustToken(t, e, "")
	for _, tk := range []string{unbound, mustToken(t, e, other.DeviceID)} {
		if _, err := e.svc.Register(ctx, "192.0.2.1", api.RegisterRequest{RegistrationToken: tk, Label: "a", ReplaceDeviceID: first.DeviceID}); httpStatus(err) != http.StatusUnauthorized {
			t.Fatalf("rotation with a token not bound to the device = %v", err)
		}
	}
	if _, err := e.svc.Authenticate(ctx, "Bearer "+first.AgentToken); err != nil {
		t.Fatalf("a refused rotation revoked the device's token: %v", err)
	}
	if _, err := e.svc.Register(ctx, "192.0.2.1", api.RegisterRequest{RegistrationToken: unbound, Label: "new"}); err != nil {
		t.Fatalf("the unbound token must still enrol a new device: %v", err)
	}
	bound := mustToken(t, e, first.DeviceID)
	if _, err := e.svc.Register(ctx, "192.0.2.1", api.RegisterRequest{RegistrationToken: bound, Label: "x"}); httpStatus(err) != http.StatusUnauthorized {
		t.Fatalf("a bound token enrolled a new device: %v", err)
	}
	tok2 := bound
	rot, err := e.svc.Register(ctx, "192.0.2.1", api.RegisterRequest{RegistrationToken: tok2, Label: "a", ReplaceDeviceID: first.DeviceID})
	if err != nil || rot.DeviceID != first.DeviceID || rot.AgentToken == first.AgentToken {
		t.Fatalf("rotate = %+v, %v", rot, err)
	}
	if _, err := e.svc.Authenticate(ctx, "Bearer "+first.AgentToken); httpStatus(err) != 401 {
		t.Fatal("old token still valid after rotation")
	}
	if _, err := e.svc.Authenticate(ctx, "Bearer "+rot.AgentToken); err != nil {
		t.Fatalf("new token rejected: %v", err)
	}
	// Expired token.
	tok3, _, _ := e.svc.NewRegistrationToken(ctx, "")
	*e.now = e.now.Add(RegistrationTTL + time.Second)
	if _, err := e.svc.Register(ctx, "192.0.2.1", api.RegisterRequest{RegistrationToken: tok3, Label: "c"}); httpStatus(err) != 401 {
		t.Fatalf("expired = %v", err)
	}
}

func TestRegisterValidatesFields(t *testing.T) {
	e := newEnv(t)
	_, err := e.svc.Register(context.Background(), "192.0.2.1", api.RegisterRequest{RegistrationToken: "x", Label: "  "})
	if httpStatus(err) != 400 {
		t.Fatalf("err = %v", err)
	}
}

func TestQuotaAndRateLimit(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	dev, _ := e.registerDevice(t)
	e.svc.SetQuotaExceeded(true)
	_, err := e.svc.Ingest(ctx, dev, fixtureFor(t, "valid", dev))
	var he *httpx.Error
	if !errors.As(err, &he) || he.Status != 503 || he.Code != api.CodeQuotaExceeded || he.RetryAfter == 0 {
		t.Fatalf("quota err = %v", err)
	}
	e.svc.SetQuotaExceeded(false)
	limited := false
	for i := 0; i < 40; i++ {
		if _, err := e.svc.Ingest(ctx, dev, fixtureFor(t, "valid", dev)); httpStatus(err) == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("per-device rate limit never triggered")
	}
}

func TestAgentConfigListsEnabledTargetsOnly(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	dev, _ := e.registerDevice(t)
	for i, en := range []bool{true, false} {
		if _, err := e.st.UpsertTarget(ctx, store.Target{ID: [...]string{"aaaaaaaa-0000-4000-8000-000000000001", "aaaaaaaa-0000-4000-8000-000000000002"}[i],
			DeviceID: dev.ID, Name: "t", URL: [...]string{"http://127.0.0.1:1/a", "http://127.0.0.1:1/b"}[i], Enabled: en, TimeoutMS: 1000}); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := e.svc.AgentConfig(ctx, dev)
	if err != nil || len(cfg.Targets) != 1 || cfg.SampleIntervalSec != 5 {
		t.Fatalf("cfg = %+v, %v", cfg, err)
	}
}

// One address exhausting its registration attempts must not block
// enrolment from another (forwarded-for headers are never consulted).
func TestRegistrationLimitIsPerClientAddress(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for range 10 {
		_, _ = e.svc.Register(ctx, "203.0.113.7", api.RegisterRequest{RegistrationToken: "guess", Label: "x"})
	}
	if _, err := e.svc.Register(ctx, "203.0.113.7", api.RegisterRequest{RegistrationToken: "guess", Label: "x"}); httpStatus(err) != 429 {
		t.Fatalf("11th attempt from one address = %v, want 429", err)
	}
	tok, _, err := e.svc.NewRegistrationToken(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Register(ctx, "192.0.2.1", api.RegisterRequest{RegistrationToken: tok, Label: "workstation"}); err != nil {
		t.Fatalf("registration from another address = %v", err)
	}
}

func mustToken(t *testing.T, e *env, forDevice string) string {
	t.Helper()
	tok, _, err := e.svc.NewRegistrationToken(context.Background(), forDevice)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}
