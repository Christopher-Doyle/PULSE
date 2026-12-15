package server

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"github.com/Christopher-Doyle/PULSE/internal/alerts"
	"github.com/Christopher-Doyle/PULSE/internal/ids"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/auth"
	"github.com/Christopher-Doyle/PULSE/internal/ingest"
	"github.com/Christopher-Doyle/PULSE/internal/metrics"
	"github.com/Christopher-Doyle/PULSE/internal/settings"
	"github.com/Christopher-Doyle/PULSE/internal/store"
	"github.com/Christopher-Doyle/PULSE/internal/stream"
	"github.com/Christopher-Doyle/PULSE/internal/testutil"
)

// Fixture clock (fixtures/README.md).
var testNow = time.Date(2026, 12, 22, 12, 0, 30, 0, time.UTC)

type harness struct {
	t      *testing.T
	srv    *httptest.Server
	st     *store.Store
	now    *time.Time
	cookie *http.Cookie
	csrf   string
	host   string
	server *Server
	auth   *auth.Manager
}

// setupBody is a valid first-run setup request, with the code read from
// the file, as the owner would.
func (h *harness) setupBody() api.SetupRequest {
	h.t.Helper()
	b, err := os.ReadFile(h.auth.SetupCode().Path)
	if err != nil {
		h.t.Fatal(err)
	}
	return api.SetupRequest{Username: "owner", Password: "a long passphrase", SetupCode: string(b)}
}

func newHarness(t *testing.T, demo bool) *harness {
	t.Helper()
	now := testNow
	clock := func() time.Time { return now }
	st, err := store.Open(filepath.Join(testutil.TempDir(t), "s.db"), store.Options{Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	if _, err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	set := settings.New(st, settings.Values{RetentionRawHours: 24, RetentionMinuteDays: 7, RetentionHourDays: 30, DiskQuotaMB: 64, DefaultSampleIntervalSec: 5})
	ing := ingest.NewService(st, set, clock)
	if err := ing.LoadDefinitions(ctx); err != nil {
		t.Fatal(err)
	}
	al, err := alerts.New(ctx, st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), clock)
	if err != nil {
		t.Fatal(err)
	}
	ing.AddObserver(al)
	h := &harness{t: t, st: st, now: &now}
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	t.Cleanup(ts.Close)
	h.host = strings.TrimPrefix(ts.URL, "http://")
	hosts := map[string]bool{h.host: true}
	static := fstest.MapFS{
		"index.html":       {Data: []byte("<!doctype html><div id=root></div>")},
		"assets/app-1.js":  {Data: []byte("console.log(1)")},
		"assets/style.css": {Data: []byte("body{}")},
	}
	am := auth.NewManager(st, false, clock).WithSetupCode(auth.SetupCode{Path: filepath.Join(testutil.TempDir(t), auth.SetupCodeFile)})
	if _, err := am.SetupCode().Ensure(); err != nil {
		t.Fatal(err)
	}
	h.auth = am
	hub := stream.New(stream.Options{Heartbeat: 20 * time.Millisecond, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	s := New(Deps{Store: st, Settings: set, Ingest: ing, Auth: am, Static: static, Live: hub,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:    clock, Hosts: hosts, Origins: AllowedOrigins(hosts, false, nil), Demo: demo, Alerts: al})
	ts.Config.Handler = s.Handler()
	h.srv = ts
	h.server = s
	return h
}

func (h *harness) do(method, path string, body any, hdr map[string]string) *http.Response {
	h.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		raw, _ := json.Marshal(b)
		rd = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, h.srv.URL+path, rd)
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if h.cookie != nil {
		req.AddCookie(h.cookie)
	}
	if h.csrf != "" && method != http.MethodGet {
		req.Header.Set(auth.CSRFHeader, h.csrf)
	}
	for k, v := range hdr {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func decodeBody[T any](t *testing.T, r *http.Response) T {
	t.Helper()
	var v T
	if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func expect(t *testing.T, r *http.Response, code int) {
	t.Helper()
	if r.StatusCode != code {
		b, _ := io.ReadAll(r.Body)
		t.Fatalf("%s %s = %d, want %d: %s", r.Request.Method, r.Request.URL.Path, r.StatusCode, code, b)
	}
}

// signIn runs first-run setup and keeps the session cookie and CSRF token.
func (h *harness) signIn() {
	h.t.Helper()
	r := h.do("POST", "/api/v1/auth/setup", h.setupBody(), nil)
	expect(h.t, r, 201)
	st := decodeBody[api.SessionState](h.t, r)
	for _, c := range r.Cookies() {
		if c.Name == auth.CookieName {
			h.cookie = c
		}
	}
	h.csrf = st.CSRFToken
}

// enrol creates a registration token as the owner and registers an agent.
func (h *harness) enrol(label string) api.RegisterResponse {
	h.t.Helper()
	r := h.do("POST", "/api/v1/registration-tokens", nil, nil)
	expect(h.t, r, 201)
	tok := decodeBody[api.RegistrationTokenView](h.t, r)
	r = h.do("POST", "/api/v1/devices/register", api.RegisterRequest{RegistrationToken: tok.Token, Label: label, Platform: "linux"}, nil)
	expect(h.t, r, 201)
	return decodeBody[api.RegisterResponse](h.t, r)
}

func fixture(t *testing.T, name, deviceID string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "batches", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var b api.IngestBatch
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	b.DeviceID = deviceID
	out, _ := json.Marshal(b)
	return out
}

func TestHealthEndpoints(t *testing.T) {
	h := newHarness(t, false)
	expect(t, h.do("GET", "/health", nil, nil), 200)
	r := h.do("GET", "/health/ready", nil, nil)
	expect(t, r, 200)
	body := decodeBody[map[string]any](t, r)
	if body["status"] != "ready" || body["version"] == nil || body["commit"] == nil {
		t.Fatalf("ready = %v", body)
	}
}

// Readiness turns 503 when housekeeping fails or stalls, or the database is
// unavailable, and says which; liveness stays 200 throughout.
func TestReadinessReportsFailures(t *testing.T) {
	h := newHarness(t, false)
	ready := func(want int) map[string]any {
		t.Helper()
		r := h.do("GET", "/health/ready", nil, nil)
		expect(t, r, want)
		body := decodeBody[map[string]any](t, r)
		checks, _ := body["checks"].(map[string]any)
		return checks
	}
	if c := ready(200); c["rollup_worker"] != "starting" || c["database"] != "ok" {
		t.Fatalf("before the first rollup: %v", c)
	}
	h.server.RecordRollup(*h.now, errors.New("disk I/O error"))
	if c := ready(503); c["rollup_worker"] != "failing" {
		t.Fatalf("failing worker: %v", c)
	}
	h.server.RecordRollup(*h.now, nil)
	if c := ready(200); c["rollup_worker"] != "ok" {
		t.Fatalf("recovered worker: %v", c)
	}
	*h.now = h.now.Add(rollupStaleAfter + time.Minute)
	if c := ready(503); c["rollup_worker"] != "stalled" {
		t.Fatalf("stalled worker: %v", c)
	}
	h.server.RecordRollup(*h.now, nil)
	ready(200)
	h.st.Close()
	if c := ready(503); c["database"] != "unavailable" {
		t.Fatalf("closed database: %v", c)
	}
	expect(t, h.do("GET", "/health", nil, nil), 200)
}

func TestHostHeaderNotAllowlistedRejected(t *testing.T) {
	h := newHarness(t, false)
	expect(t, h.do("GET", "/health", nil, map[string]string{"Host": "evil.example:4320"}), 400)
	expect(t, h.do("GET", "/api/v1/auth/session", nil, map[string]string{"Host": "rebind.attacker.test"}), 400)
}

func TestCrossOriginMutationRejected(t *testing.T) {
	h := newHarness(t, false)
	r := h.do("POST", "/api/v1/auth/setup", h.setupBody(),
		map[string]string{"Origin": "https://evil.example"})
	expect(t, r, 403)
	r = h.do("POST", "/api/v1/auth/setup", h.setupBody(),
		map[string]string{"Sec-Fetch-Site": "cross-site"})
	expect(t, r, 403)
	// Same-origin is fine.
	r = h.do("POST", "/api/v1/auth/setup", h.setupBody(),
		map[string]string{"Origin": "http://" + h.host})
	expect(t, r, 201)
	if r.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("no CORS headers may be sent")
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := newHarness(t, false)
	r := h.do("GET", "/", nil, nil)
	expect(t, r, 200)
	for k, want := range map[string]string{
		"X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY", "Referrer-Policy": "no-referrer",
	} {
		if r.Header.Get(k) != want {
			t.Errorf("%s = %q", k, r.Header.Get(k))
		}
	}
	if !strings.Contains(r.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Errorf("CSP = %q", r.Header.Get("Content-Security-Policy"))
	}
	if r.Header.Get("X-Correlation-ID") == "" {
		t.Error("missing correlation ID")
	}
}

func TestAuthFlowAndCSRF(t *testing.T) {
	h := newHarness(t, false)
	st := decodeBody[api.SessionState](t, h.do("GET", "/api/v1/auth/session", nil, nil))
	if st.State != auth.StateSetupRequired {
		t.Fatalf("state = %+v", st)
	}
	expect(t, h.do("GET", "/api/v1/devices", nil, nil), 401)
	h.signIn()
	expect(t, h.do("GET", "/api/v1/devices", nil, nil), 200)
	// Second setup is a conflict.
	expect(t, h.do("POST", "/api/v1/auth/setup", api.SetupRequest{Username: "x", Password: "another long one", SetupCode: "anything"}, nil), 409)
	// Mutation without CSRF token is refused.
	csrf := h.csrf
	h.csrf = ""
	expect(t, h.do("POST", "/api/v1/registration-tokens", nil, nil), 403)
	h.csrf = "wrong"
	expect(t, h.do("POST", "/api/v1/registration-tokens", nil, nil), 403)
	h.csrf = csrf
	expect(t, h.do("POST", "/api/v1/registration-tokens", nil, nil), 201)
	// Logout, then login with wrong and right passwords.
	expect(t, h.do("POST", "/api/v1/auth/logout", nil, nil), 204)
	h.cookie, h.csrf = nil, ""
	expect(t, h.do("GET", "/api/v1/devices", nil, nil), 401)
	expect(t, h.do("POST", "/api/v1/auth/login", api.Credentials{Username: "owner", Password: "not the passphrase"}, nil), 401)
	expect(t, h.do("POST", "/api/v1/auth/login", api.Credentials{Username: "owner", Password: "a long passphrase"}, nil), 200)
}

func TestSetupValidatesCredentials(t *testing.T) {
	h := newHarness(t, false)
	bad := h.setupBody()
	bad.Username, bad.Password = "Ádmin", "short"
	r := h.do("POST", "/api/v1/auth/setup", bad, nil)
	expect(t, r, 400)
	e := decodeBody[api.ErrorResponse](t, r)
	if len(e.Error.Fields) != 2 || e.Error.CorrelationID == "" {
		t.Fatalf("error = %+v", e)
	}
	// Unknown field (mass assignment) rejected.
	expect(t, h.do("POST", "/api/v1/auth/setup", `{"username":"owner","password":"a long passphrase","setup_code":"x","role":"admin"}`, nil), 400)
}

// Reaching the server is not enough to claim it: setup needs the code the
// server wrote to its data directory.
func TestSetupNeedsTheSetupCode(t *testing.T) {
	h := newHarness(t, false)
	for _, body := range []any{
		api.Credentials{Username: "owner", Password: "a long passphrase"},
		api.SetupRequest{Username: "owner", Password: "a long passphrase", SetupCode: "AAAA-BBBB-CCCC-DDDD-EEEE"},
	} {
		r := h.do("POST", "/api/v1/auth/setup", body, nil)
		expect(t, r, 400)
		if e := decodeBody[api.ErrorResponse](t, r); len(e.Error.Fields) != 1 || e.Error.Fields[0].Field != "setup_code" {
			t.Fatalf("error = %+v", e)
		}
	}
	st := decodeBody[api.SessionState](t, h.do("GET", "/api/v1/auth/session", nil, nil))
	if st.State != auth.StateSetupRequired {
		t.Fatalf("a refused setup changed the state: %+v", st)
	}
	h.signIn()
}

func TestIngestOverHTTP(t *testing.T) {
	h := newHarness(t, false)
	h.signIn()
	reg := h.enrol("workstation")
	bearer := map[string]string{"Authorization": "Bearer " + reg.AgentToken}

	r := h.do("POST", "/api/v1/ingest", fixture(t, "valid", reg.DeviceID), bearer)
	expect(t, r, 202)
	if res := decodeBody[api.IngestResult](t, r); res.Accepted != 6 {
		t.Fatalf("accepted = %+v", res)
	}
	r = h.do("POST", "/api/v1/ingest", fixture(t, "duplicate", reg.DeviceID), bearer)
	expect(t, r, 202)
	if res := decodeBody[api.IngestResult](t, r); res.Accepted != 0 || res.Duplicates != 6 {
		t.Fatalf("duplicate = %+v", res)
	}
	expect(t, h.do("POST", "/api/v1/ingest", fixture(t, "future_dated", reg.DeviceID), bearer), 422)
	expect(t, h.do("POST", "/api/v1/ingest", fixture(t, "oversized", reg.DeviceID), bearer), 413)
	expect(t, h.do("POST", "/api/v1/ingest", fixture(t, "bad_metric_name", reg.DeviceID), bearer), 422)
	expect(t, h.do("POST", "/api/v1/ingest", fixture(t, "valid", reg.DeviceID), map[string]string{"Authorization": "Bearer pulse_at_invalid"}), 401)
	expect(t, h.do("POST", "/api/v1/ingest", fixture(t, "valid", reg.DeviceID), nil), 401)
	huge := append([]byte(`{"device_id":"`+reg.DeviceID+`","samples":[`), bytes.Repeat([]byte(" "), api.MaxIngestBodyBytes)...)
	expect(t, h.do("POST", "/api/v1/ingest", huge, bearer), 413)

	r = h.do("GET", "/api/v1/agent/config", nil, bearer)
	expect(t, r, 200)
	if cfg := decodeBody[api.AgentConfig](t, r); cfg.DeviceID != reg.DeviceID || cfg.SampleIntervalSec != 5 {
		t.Fatalf("config = %+v", cfg)
	}

	devs := decodeBody[struct{ Devices []api.DeviceView }](t, h.do("GET", "/api/v1/devices", nil, nil))
	if len(devs.Devices) != 1 {
		t.Fatalf("devices = %+v", devs)
	}
	d := devs.Devices[0]
	if d.Status != api.StatusHealthy || d.Latest[metrics.CPUUtilisation].Value != 44.9 || d.Agent == nil || d.HeartbeatAgeSec == nil {
		t.Fatalf("device view = %+v", d)
	}
	ov := decodeBody[struct {
		Sparklines map[string]map[string][][2]float64 `json:"sparklines"`
	}](t, h.do("GET", "/api/v1/overview", nil, nil))
	if cpu := ov.Sparklines[reg.DeviceID][metrics.CPUUtilisation]; len(cpu) == 0 || cpu[len(cpu)-1][1] != 43.5 { // 42.1 and 44.9 share a 10 s bucket
		t.Fatalf("sparklines = %+v", ov.Sparklines)
	}

	// After the liveness window the same device reads offline.
	*h.now = h.now.Add(31 * time.Second)
	d = decodeBody[api.DeviceView](t, h.do("GET", "/api/v1/devices/"+reg.DeviceID, nil, nil))
	if d.Status != api.StatusOffline {
		t.Fatalf("status after silence = %s", d.Status)
	}
}

func TestQueryAndExport(t *testing.T) {
	h := newHarness(t, false)
	h.signIn()
	reg := h.enrol("=cmd|' /C calc'!A0")
	bearer := map[string]string{"Authorization": "Bearer " + reg.AgentToken}
	expect(t, h.do("POST", "/api/v1/ingest", fixture(t, "valid", reg.DeviceID), bearer), 202)

	q := "/api/v1/metrics/query?device_id=" + reg.DeviceID + "&metric=cpu.utilisation&resolution=raw&from=2026-12-22T11:00:00Z&to=2026-12-22T12:00:30Z"
	r := h.do("GET", q, nil, nil)
	expect(t, r, 200)
	ser := decodeBody[api.Series](t, r)
	if len(ser.Points) != 2 || ser.Unit != "percent" {
		t.Fatalf("series = %+v", ser)
	}
	if len(ser.Gaps) != 1 || !ser.Gaps[0].To.Equal(ser.Points[0].T) {
		t.Fatalf("expected one leading gap before the first sample, got %+v", ser.Gaps)
	}
	// The fixture agent started at 11:59:50, so its first 10 s of CPU are a warm-up.
	if len(ser.Annotations) != 1 || ser.Annotations[0].Kind != "warmup" {
		t.Fatalf("annotations = %+v", ser.Annotations)
	}

	for _, bad := range []string{
		"/api/v1/metrics/query?device_id=x&metric=cpu.utilisation&resolution=raw&from=2026-12-22T11:00:00Z&to=2026-12-22T12:00:00Z",
		"/api/v1/metrics/query?device_id=" + reg.DeviceID + "&metric=../etc&resolution=raw&from=2026-12-22T11:00:00Z&to=2026-12-22T12:00:00Z",
		"/api/v1/metrics/query?device_id=" + reg.DeviceID + "&metric=cpu.utilisation&resolution=raw&from=2026-12-20T00:00:00Z&to=2026-12-22T12:00:00Z",
		"/api/v1/metrics/query?device_id=" + reg.DeviceID + "&metric=cpu.utilisation&resolution=5s&from=2026-12-22T11:00:00Z&to=2026-12-22T12:00:00Z",
	} {
		expect(t, h.do("GET", bad, nil, nil), 400)
	}

	r = h.do("GET", strings.Replace(q, "/query?", "/export?", 1), nil, nil)
	expect(t, r, 200)
	if cd := r.Header.Get("Content-Disposition"); cd != `attachment; filename="pulse-cpu-utilisation-raw-20261222T110000Z.csv"` {
		t.Fatalf("content-disposition = %s", cd)
	}
	rows, err := csv.NewReader(r.Body).ReadAll()
	if err != nil || len(rows) != 3 {
		t.Fatalf("csv rows = %v, %v", rows, err)
	}
	if !strings.HasPrefix(rows[1][1], "'=") {
		t.Fatalf("formula-like label not neutralised: %q", rows[1][1])
	}
	if rows[1][10] != "false" || rows[1][6] != "42.1" {
		t.Fatalf("row = %v", rows[1])
	}
}

func TestDestructiveActionsNeedTypedConfirmation(t *testing.T) {
	h := newHarness(t, false)
	h.signIn()
	reg := h.enrol("lab-box")
	expect(t, h.do("DELETE", "/api/v1/devices/"+reg.DeviceID, api.DeleteConfirm{ConfirmLabel: "lab"}, nil), 400)
	expect(t, h.do("POST", "/api/v1/data/purge", api.PurgeConfirm{Confirm: "purge"}, nil), 400)
	expect(t, h.do("POST", "/api/v1/data/purge", api.PurgeConfirm{Confirm: "PURGE"}, nil), 200)
	expect(t, h.do("DELETE", "/api/v1/devices/"+reg.DeviceID, api.DeleteConfirm{ConfirmLabel: "lab-box"}, nil), 204)
	expect(t, h.do("GET", "/api/v1/devices/"+reg.DeviceID, nil, nil), 404)
	expect(t, h.do("GET", "/api/v1/devices/not-a-uuid", nil, nil), 404)
}

func TestSettingsRoundTrip(t *testing.T) {
	h := newHarness(t, false)
	h.signIn()
	r := h.do("GET", "/api/v1/settings", nil, nil)
	expect(t, r, 200)
	v := decodeBody[api.SettingsView](t, r)
	if v.RetentionRawHours != 24 || v.ReadOnly {
		t.Fatalf("settings = %+v", v)
	}
	r = h.do("PUT", "/api/v1/settings", map[string]int{"retention_raw_hours": 12}, nil)
	expect(t, r, 200)
	if v = decodeBody[api.SettingsView](t, r); v.RetentionRawHours != 12 {
		t.Fatalf("after put = %+v", v)
	}
	r = h.do("PUT", "/api/v1/settings", map[string]int{"retention_hour_days": 2}, nil)
	expect(t, r, 400)
}

func TestDemoSessionIsReadOnly(t *testing.T) {
	h := newHarness(t, true)
	r := h.do("GET", "/api/v1/auth/session", nil, nil)
	expect(t, r, 200)
	st := decodeBody[api.SessionState](t, r)
	if st.State != auth.StateDemo || !st.ReadOnly {
		t.Fatalf("demo state = %+v", st)
	}
	for _, c := range r.Cookies() {
		if c.Name == auth.CookieName {
			h.cookie = c
		}
	}
	h.csrf = st.CSRFToken
	expect(t, h.do("GET", "/api/v1/devices", nil, nil), 200)
	expect(t, h.do("GET", "/api/v1/alerts", nil, nil), 200)
	expect(t, h.do("POST", "/api/v1/alerts/"+ids.NewUUID()+"/ack", nil, nil), 403)
	expect(t, h.do("PUT", "/api/v1/alert-rules/"+ids.NewUUID(), api.AlertRuleInput{Name: "x", Metric: "cpu.utilisation", Op: ">", Threshold: 1, ClearThreshold: 1}, nil), 403)
	expect(t, h.do("GET", "/api/v1/service-targets", nil, nil), 200)
	expect(t, h.do("PUT", "/api/v1/service-targets/"+ids.NewUUID(), map[string]any{"device_id": ids.NewUUID(), "name": "x", "url": "https://example.com/"}, nil), 403)
	expect(t, h.do("DELETE", "/api/v1/service-targets/"+ids.NewUUID(), nil, nil), 403)
	r = h.do("POST", "/api/v1/registration-tokens", nil, nil)
	expect(t, r, 403)
	if e := decodeBody[api.ErrorResponse](t, r); e.Error.Code != api.CodeReadOnlyDemo {
		t.Fatalf("code = %s", e.Error.Code)
	}
	expect(t, h.do("POST", "/api/v1/auth/login", api.Credentials{Username: "owner", Password: "a long passphrase"}, nil), 403)
}

func TestStaticServingAndTraversal(t *testing.T) {
	h := newHarness(t, false)
	r := h.do("GET", "/devices/abc", nil, nil)
	expect(t, r, 200)
	if b, _ := io.ReadAll(r.Body); !strings.Contains(string(b), "root") {
		t.Fatal("client route did not get the SPA shell")
	}
	r = h.do("GET", "/assets/app-1.js", nil, nil)
	expect(t, r, 200)
	if !strings.Contains(r.Header.Get("Cache-Control"), "immutable") {
		t.Fatal("assets should be cached immutably")
	}
	expect(t, h.do("GET", "/assets/missing.js", nil, nil), 404)
	expect(t, h.do("GET", "/assets/../../go.mod", nil, nil), 404)
	expect(t, h.do("GET", "/api/v1/nope", nil, nil), 404)
	expect(t, h.do("POST", "/", nil, nil), 405)
}

func TestAlertsOverHTTP(t *testing.T) {
	h := newHarness(t, false)
	h.signIn()
	reg := h.enrol("workstation")
	ruleID := ids.NewUUID()
	zero := 0
	in := api.AlertRuleInput{Name: "Busy", Metric: "cpu.utilisation", Op: ">", Threshold: 40, ClearThreshold: 30,
		DurationSec: &zero, ClearDurationSec: &zero, CooldownSec: &zero}

	r := h.do("PUT", "/api/v1/alert-rules/"+ruleID, in, nil)
	expect(t, r, 201)
	rule := decodeBody[api.AlertRuleView](t, r)
	if rule.Version != 1 || rule.Sentence != "cpu.utilisation > 40 % for 0 s, clears < 30 % for 0 s, cooldown 0 s" {
		t.Fatalf("rule = %+v", rule)
	}
	expect(t, h.do("PUT", "/api/v1/alert-rules/"+ruleID, in, nil), 409)
	expect(t, h.do("PUT", "/api/v1/alert-rules/not-a-uuid", in, nil), 404)
	r = h.do("PUT", "/api/v1/alert-rules/"+ids.NewUUID(), map[string]any{"name": "x", "role": "admin"}, nil)
	expect(t, r, 400)

	// The fixture's CPU samples (42.1, 44.9) breach the rule immediately.
	expect(t, h.do("POST", "/api/v1/ingest", fixture(t, "valid", reg.DeviceID),
		map[string]string{"Authorization": "Bearer " + reg.AgentToken}), 202)
	r = h.do("GET", "/api/v1/alerts?state=firing,recovering", nil, nil)
	expect(t, r, 200)
	list := decodeBody[struct{ Alerts []api.AlertView }](t, r)
	if len(list.Alerts) != 1 || list.Alerts[0].DeviceLabel != "workstation" || list.Alerts[0].Sentence != rule.Sentence {
		t.Fatalf("alerts = %+v", list.Alerts)
	}
	id := list.Alerts[0].ID
	ov := decodeBody[struct {
		Devices      []api.DeviceView `json:"devices"`
		ActiveAlerts []api.AlertView  `json:"active_alerts"`
	}](t, h.do("GET", "/api/v1/overview", nil, nil))
	if len(ov.ActiveAlerts) != 1 || ov.Devices[0].ActiveAlerts != 1 {
		t.Fatalf("overview = %+v", ov)
	}

	r = h.do("POST", "/api/v1/alerts/"+id+"/ack", nil, nil)
	expect(t, r, 200)
	if v := decodeBody[api.AlertView](t, r); v.AcknowledgedBy == nil || *v.AcknowledgedBy != "owner" {
		t.Fatalf("ack = %+v", v)
	}
	r = h.do("GET", "/api/v1/alerts/"+id, nil, nil)
	expect(t, r, 200)
	if d := decodeBody[api.AlertDetail](t, r); len(d.Events) != 2 || d.Events[1].To != "firing" {
		t.Fatalf("detail = %+v", d)
	}
	expect(t, h.do("GET", "/api/v1/alerts/"+ids.NewUUID(), nil, nil), 404)
	expect(t, h.do("GET", "/api/v1/alerts?state=bogus", nil, nil), 400)
	if act := decodeBody[struct{ Alerts []api.AlertView }](t, h.do("GET", "/api/v1/alerts?state=active", nil, nil)); len(act.Alerts) != 1 {
		t.Fatalf("active = %+v", act)
	}
	// Omitted durations take the spec defaults.
	r = h.do("PUT", "/api/v1/alert-rules/"+ids.NewUUID(), api.AlertRuleInput{Name: "Defaults", Metric: "memory.utilisation",
		Op: ">", Threshold: 90, ClearThreshold: 80}, nil)
	expect(t, r, 201)
	if d := decodeBody[api.AlertRuleView](t, r); d.DurationSec != 60 || d.ClearDurationSec != 30 || d.CooldownSec != 300 {
		t.Fatalf("defaults = %+v", d)
	}
	expect(t, h.do("GET", "/api/v1/alerts?limit=9999", nil, nil), 400)

	r = h.do("GET", "/api/v1/alert-rules", nil, nil)
	rules := decodeBody[struct{ Rules []api.AlertRuleView }](t, r)
	open := map[string]int{}
	for _, x := range rules.Rules {
		open[x.Name] = x.OpenAlerts
	}
	if len(rules.Rules) != 2 || open["Busy"] != 1 || open["Defaults"] != 0 {
		t.Fatalf("rules = %+v", rules)
	}
	expect(t, h.do("DELETE", "/api/v1/alert-rules/"+ruleID, nil, nil), 204)
	expect(t, h.do("DELETE", "/api/v1/alert-rules/"+ruleID, nil, nil), 404)
}

func TestServiceTargetsOverHTTP(t *testing.T) {
	h := newHarness(t, false)
	h.signIn()
	reg := h.enrol("nas")
	id := ids.NewUUID()
	put := func(id string, body map[string]any) *http.Response {
		return h.do("PUT", "/api/v1/service-targets/"+id, body, nil)
	}
	target := map[string]any{"device_id": reg.DeviceID, "name": "Photos", "url": "HTTP://192.168.1.20:80/health", "allow_local": true}

	// Request-forgery shapes are refused before anything is stored.
	for _, bad := range []map[string]any{
		{"device_id": reg.DeviceID, "name": "meta", "url": "http://169.254.169.254/latest/meta-data/", "allow_local": true},
		{"device_id": reg.DeviceID, "name": "meta6", "url": "http://[fd00:ec2::254]/", "allow_local": true},
		{"device_id": reg.DeviceID, "name": "lan", "url": "http://192.168.1.20/health"},
		{"device_id": reg.DeviceID, "name": "loop", "url": "http://localhost:8080/"},
		{"device_id": reg.DeviceID, "name": "file", "url": "file:///etc/passwd", "allow_local": true},
		{"device_id": reg.DeviceID, "name": "creds", "url": "https://user:pw@example.com/", "allow_local": true},
		{"device_id": reg.DeviceID, "name": "", "url": "https://example.com/"},
		{"device_id": reg.DeviceID, "name": "slow", "url": "https://example.com/", "timeout_ms": 60000},
		{"device_id": ids.NewUUID(), "name": "nobody", "url": "https://example.com/"},
		{"device_id": reg.DeviceID, "name": "extra", "url": "https://example.com/", "headers": map[string]string{"Authorization": "x"}},
	} {
		r := put(ids.NewUUID(), bad)
		expect(t, r, 400)
	}

	r := put(id, target)
	expect(t, r, 201)
	v := decodeBody[api.ServiceTargetView](t, r)
	if v.URL != "http://192.168.1.20/health" || !v.Enabled || v.TimeoutMS != 3000 || v.DeviceLabel != "nas" || v.Latest != nil || v.SuccessRate1h != nil {
		t.Fatalf("created = %+v", v)
	}
	// The same endpoint under another spelling is a duplicate.
	expect(t, put(ids.NewUUID(), map[string]any{"device_id": reg.DeviceID, "name": "dup", "url": "http://192.168.1.20/health", "allow_local": true}), 409)
	other := h.enrol("laptop")
	expect(t, put(id, map[string]any{"device_id": other.DeviceID, "name": "Photos", "url": "http://192.168.1.20/health", "allow_local": true}), 400)

	// The agent is told about it and its results are stored.
	r = h.do("GET", "/api/v1/agent/config", nil, map[string]string{"Authorization": "Bearer " + reg.AgentToken})
	expect(t, r, 200)
	if cfg := decodeBody[api.AgentConfig](t, r); len(cfg.Targets) != 1 || cfg.Targets[0].URL != v.URL || !cfg.Targets[0].AllowLocal {
		t.Fatalf("agent config targets = %+v", cfg.Targets)
	}
	now := (*h.now).UTC()
	code, lat := 200, int64(31)
	batch := api.IngestBatch{DeviceID: reg.DeviceID, BatchID: ids.NewUUID(), HealthChecks: []api.HealthCheckResult{
		{TargetID: id, ObservedAt: now.Add(-time.Minute), Seq: 1, Success: true, StatusCode: &code, LatencyMS: &lat},
		{TargetID: id, ObservedAt: now.Add(-30 * time.Second), Seq: 2, Error: "timeout"},
		{TargetID: id, ObservedAt: now, Seq: 3, Error: "refused"},
	}}
	r = h.do("POST", "/api/v1/ingest", batch, map[string]string{"Authorization": "Bearer " + reg.AgentToken})
	expect(t, r, 202)
	withTarget := decodeBody[api.IngestResult](t, r).ConfigVersion
	if withTarget == "" {
		t.Fatal("the ingest result carries no config version")
	}
	// Another device cannot report for this target.
	batch.DeviceID, batch.BatchID = other.DeviceID, ids.NewUUID()
	expect(t, h.do("POST", "/api/v1/ingest", batch, map[string]string{"Authorization": "Bearer " + other.AgentToken}), 422)

	r = h.do("GET", "/api/v1/service-targets?device_id="+reg.DeviceID, nil, nil)
	expect(t, r, 200)
	list := decodeBody[struct{ Targets []api.ServiceTargetView }](t, r)
	if len(list.Targets) != 1 {
		t.Fatalf("targets = %+v", list.Targets)
	}
	got := list.Targets[0]
	if got.ConsecutiveFailures != 2 || got.Checks1h != 3 || got.SuccessRate1h == nil || *got.SuccessRate1h < 0.33 || *got.SuccessRate1h > 0.34 ||
		got.Latest == nil || got.Latest.Error != "refused" {
		t.Fatalf("summary = %+v", got)
	}
	r = h.do("GET", "/api/v1/service-targets/"+id+"/checks?limit=2", nil, nil)
	expect(t, r, 200)
	checks := decodeBody[struct{ Checks []api.HealthCheckView }](t, r)
	if len(checks.Checks) != 2 || checks.Checks[0].Error != "refused" || checks.Checks[1].Error != "timeout" {
		t.Fatalf("checks = %+v", checks.Checks)
	}
	expect(t, h.do("GET", "/api/v1/service-targets/"+id+"/checks?limit=0", nil, nil), 400)
	expect(t, h.do("GET", "/api/v1/service-targets/"+ids.NewUUID()+"/checks", nil, nil), 404)

	// Disabling keeps it listed but stops the agent probing it.
	target["enabled"] = false
	expect(t, put(id, target), 200)
	r = h.do("GET", "/api/v1/agent/config", nil, map[string]string{"Authorization": "Bearer " + reg.AgentToken})
	if cfg := decodeBody[api.AgentConfig](t, r); len(cfg.Targets) != 0 || cfg.Version == withTarget || cfg.Version == "" {
		t.Fatalf("after disabling: targets %+v, version %q (was %q)", cfg.Targets, cfg.Version, withTarget)
	}
	expect(t, h.do("DELETE", "/api/v1/service-targets/"+id, nil, nil), 204)
	expect(t, h.do("DELETE", "/api/v1/service-targets/"+id, nil, nil), 404)
	expect(t, h.do("GET", "/api/v1/service-targets/"+id+"/checks", nil, nil), 404)
}

// A token the owner binds to a device re-registers that device and nothing
// else; an ordinary enrolment token cannot take a device over.
func TestReRegistrationNeedsATokenBoundToTheDevice(t *testing.T) {
	h := newHarness(t, false)
	h.signIn()
	dev := h.enrol("workstation")

	r := h.do("POST", "/api/v1/registration-tokens", nil, nil)
	expect(t, r, 201)
	unbound := decodeBody[api.RegistrationTokenView](t, r)
	expect(t, h.do("POST", "/api/v1/devices/register",
		api.RegisterRequest{RegistrationToken: unbound.Token, Label: "x", ReplaceDeviceID: dev.DeviceID}, nil), 401)

	expect(t, h.do("POST", "/api/v1/registration-tokens", map[string]string{"device_id": "not-a-uuid"}, nil), 400)
	expect(t, h.do("POST", "/api/v1/registration-tokens", map[string]string{"device_id": "00000000-0000-4000-8000-000000000000"}, nil), 404)

	r = h.do("POST", "/api/v1/registration-tokens", api.RegistrationTokenRequest{DeviceID: dev.DeviceID}, nil)
	expect(t, r, 201)
	bound := decodeBody[api.RegistrationTokenView](t, r)
	if bound.ForDeviceID == nil || *bound.ForDeviceID != dev.DeviceID {
		t.Fatalf("for_device_id = %v", bound.ForDeviceID)
	}
	r = h.do("POST", "/api/v1/devices/register",
		api.RegisterRequest{RegistrationToken: bound.Token, Label: "x", ReplaceDeviceID: dev.DeviceID}, nil)
	expect(t, r, 201)
	if got := decodeBody[api.RegisterResponse](t, r); got.DeviceID != dev.DeviceID || got.AgentToken == dev.AgentToken {
		t.Fatalf("re-registration = %+v", got)
	}
}

// A JSON body must say so. Browsers can send form and text bodies across
// sites without a preflight, so those content types, or none, are refused.
func TestMutationsRequireAJSONContentType(t *testing.T) {
	h := newHarness(t, false)
	h.signIn()
	for _, ct := range []string{"", "text/plain", "application/x-www-form-urlencoded"} {
		req, _ := http.NewRequest("PUT", h.srv.URL+"/api/v1/settings", strings.NewReader(`{"retention_raw_hours":24}`))
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		req.AddCookie(h.cookie)
		req.Header.Set(auth.CSRFHeader, h.csrf)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnsupportedMediaType {
			t.Errorf("content type %q: status %d, want 415", ct, resp.StatusCode)
		}
	}
}

// An open event stream ends once its session does: here, by signing out.
func TestSigningOutEndsTheEventStream(t *testing.T) {
	h := newHarness(t, false)
	h.signIn()
	req, _ := http.NewRequest("GET", h.srv.URL+"/api/v1/live", nil)
	req.AddCookie(h.cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	expect(t, resp, 200)
	ended := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, resp.Body)
		ended <- err
	}()
	select {
	case <-ended:
		t.Fatal("stream ended while signed in")
	case <-time.After(100 * time.Millisecond):
	}
	expect(t, h.do("POST", "/api/v1/auth/logout", nil, nil), 204)
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		t.Fatal("stream kept running after sign-out")
	}
}
