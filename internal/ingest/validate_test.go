package ingest

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/metrics"
)

// Fixture clock (see fixtures/README.md).
var fixtureNow = time.Date(2026, 12, 22, 12, 0, 30, 0, time.UTC)

const fixtureDevice = "7d3f0a52-1c4e-4b8a-9f2d-6e5b4a3c2d10"

func loadFixture(t *testing.T, name string) api.IngestBatch {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "batches", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var b api.IngestBatch
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func rules() Rules {
	defs := map[string]metrics.Definition{}
	for _, d := range metrics.Builtin() {
		defs[d.Name] = d
	}
	return Rules{
		DeviceID: fixtureDevice, Definitions: defs, TargetIDs: map[string]bool{},
		Now: fixtureNow, Horizon: fixtureNow.Add(-24 * time.Hour),
	}
}

func fieldsOf(t *testing.T, err error) []string {
	t.Helper()
	var fe FieldErrors
	if !errors.As(err, &fe) {
		t.Fatalf("err = %v, want FieldErrors", err)
	}
	var out []string
	for _, f := range fe {
		out = append(out, f.Field)
	}
	return out
}

func TestValidFixtureAccepted(t *testing.T) {
	v, err := Validate(loadFixture(t, "valid"), rules())
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Samples) != 6 || v.Agent == nil || v.Agent.AgentVersion != "1.0.0" {
		t.Fatalf("validated = %+v", v)
	}
	if v.Samples[2].LabelsJSON != `{"volume":"C:"}` {
		t.Fatalf("labels json = %s", v.Samples[2].LabelsJSON)
	}
}

func TestFutureDatedFixtureRejected(t *testing.T) {
	_, err := Validate(loadFixture(t, "future_dated"), rules())
	if f := fieldsOf(t, err); len(f) != 1 || f[0] != "samples[0].observed_at" {
		t.Fatalf("fields = %v", f)
	}
}

// Clock skew: exactly 2 minutes ahead is accepted, beyond is not.
func TestFutureSkewBoundary(t *testing.T) {
	b := loadFixture(t, "future_dated")
	b.Samples[0].ObservedAt = fixtureNow.Add(api.MaxFutureSkew)
	if _, err := Validate(b, rules()); err != nil {
		t.Fatalf("sample exactly 2 min ahead rejected: %v", err)
	}
	b.Samples[0].ObservedAt = fixtureNow.Add(api.MaxFutureSkew + time.Millisecond)
	if _, err := Validate(b, rules()); err == nil {
		t.Fatal("sample beyond 2 min ahead accepted")
	}
}

func TestOldSampleBeyondHorizonRejected(t *testing.T) {
	b := loadFixture(t, "future_dated")
	b.Samples[0].ObservedAt = fixtureNow.Add(-25 * time.Hour)
	if f := fieldsOf(t, mustErr(Validate(b, rules()))); f[0] != "samples[0].observed_at" {
		t.Fatalf("fields = %v", f)
	}
}

func mustErr(_ Validated, err error) error { return err }

func TestOversizedFixtureRejected(t *testing.T) {
	_, err := Validate(loadFixture(t, "oversized"), rules())
	var le *LimitError
	if !errors.As(err, &le) {
		t.Fatalf("err = %v, want LimitError", err)
	}
}

func TestBadMetricNameRejectsWholeBatch(t *testing.T) {
	v, err := Validate(loadFixture(t, "bad_metric_name"), rules())
	if f := fieldsOf(t, err); f[0] != "samples[0].name" {
		t.Fatalf("fields = %v", f)
	}
	if len(v.Samples) != 0 {
		t.Fatal("no rows may be returned when the batch is invalid")
	}
}

func TestDeviceMismatchRejected(t *testing.T) {
	r := rules()
	r.DeviceID = "00000000-0000-4000-8000-000000000000"
	if _, err := Validate(loadFixture(t, "valid"), r); !errors.Is(err, ErrDeviceMismatch) {
		t.Fatalf("err = %v", err)
	}
}

func TestSampleFieldRules(t *testing.T) {
	cases := []struct {
		name  string
		mut   func(*api.Sample)
		field string
	}{
		{"unit mismatch", func(s *api.Sample) { s.Unit = "bytes" }, "samples[0].unit"},
		{"NaN", func(s *api.Sample) { s.Value = math.NaN() }, "samples[0].value"},
		{"percent above 100", func(s *api.Sample) { s.Value = 100.5 }, "samples[0].value"},
		{"negative percent", func(s *api.Sample) { s.Value = -1 }, "samples[0].value"},
		{"negative seq", func(s *api.Sample) { s.Seq = -1 }, "samples[0].seq"},
		{"missing time", func(s *api.Sample) { s.ObservedAt = time.Time{} }, "samples[0].observed_at"},
		{"too many labels", func(s *api.Sample) {
			s.Labels = map[string]string{}
			for i := 0; i < 9; i++ {
				s.Labels[string(rune('a'+i))] = "x"
			}
		}, "samples[0].labels"},
		{"bad label key", func(s *api.Sample) { s.Labels = map[string]string{"Bad-Key": "x"} }, "samples[0].labels"},
		{"long label value", func(s *api.Sample) { s.Labels = map[string]string{"k": strings.Repeat("x", 65)} }, "samples[0].labels"},
		{"control char label", func(s *api.Sample) { s.Labels = map[string]string{"k": "a\x00b"} }, "samples[0].labels"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := loadFixture(t, "valid")
			c.mut(&b.Samples[0])
			f := fieldsOf(t, mustErr(Validate(b, rules())))
			if f[0] != c.field {
				t.Fatalf("fields = %v, want %s", f, c.field)
			}
		})
	}
}

func TestHealthCheckRules(t *testing.T) {
	target := "11111111-2222-4333-8444-555555555555"
	r := rules()
	r.TargetIDs = map[string]bool{target: true}
	code := 200
	ok := api.HealthCheckResult{TargetID: target, ObservedAt: fixtureNow, Seq: 1, Success: true, StatusCode: &code}
	b := loadFixture(t, "valid")
	b.HealthChecks = []api.HealthCheckResult{ok}
	v, err := Validate(b, r)
	if err != nil || len(v.Checks) != 1 {
		t.Fatalf("valid check: %+v %v", v, err)
	}
	bad := ok
	bad.TargetID = "99999999-2222-4333-8444-555555555555"
	b.HealthChecks = []api.HealthCheckResult{bad}
	if f := fieldsOf(t, mustErr(Validate(b, r))); f[0] != "health_checks[0].target_id" {
		t.Fatalf("foreign target fields = %v", f)
	}
	inconsistent := ok
	inconsistent.Error = "timeout"
	b.HealthChecks = []api.HealthCheckResult{inconsistent}
	if f := fieldsOf(t, mustErr(Validate(b, r))); f[0] != "health_checks[0].error" {
		t.Fatalf("fields = %v", f)
	}
}

func TestBatchIDMustBeUUID(t *testing.T) {
	b := loadFixture(t, "valid")
	b.BatchID = "../../etc"
	if f := fieldsOf(t, mustErr(Validate(b, rules()))); f[0] != "batch_id" {
		t.Fatalf("fields = %v", f)
	}
}
