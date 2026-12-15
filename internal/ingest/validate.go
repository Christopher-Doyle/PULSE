// Package ingest validates and stores metric batches from agents and the
// synthetic demo source (PU-F03).
package ingest

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/ids"
	"github.com/Christopher-Doyle/PULSE/internal/metrics"
	"github.com/Christopher-Doyle/PULSE/internal/store"
)

var (
	labelKeyRE   = regexp.MustCompile(`^[a-z][a-z0-9_.]{0,31}$`)
	errorCodeRE  = regexp.MustCompile(`^[a-z_]{0,32}$`)
	agentStateOK = map[string]bool{"": true, api.StatusStarting: true, api.StatusHealthy: true, api.StatusDegraded: true}
)

// maxSeq keeps sequence numbers exactly representable in JSON numbers.
const maxSeq = 1<<53 - 1

// Rules are the inputs validation needs besides the batch itself.
type Rules struct {
	DeviceID    string
	Definitions map[string]metrics.Definition
	// TargetIDs are the targets owned by the device.
	TargetIDs map[string]bool
	Now       time.Time
	// Horizon is the oldest acceptable observed_at (raw retention).
	Horizon time.Time
}

// Validated is a batch converted to store rows.
type Validated struct {
	Samples []store.SampleRow
	Checks  []store.CheckRow
	Agent   *store.AgentStatus
}

// LimitError is returned when the batch exceeds a size cap (413).
type LimitError struct{ Msg string }

func (e *LimitError) Error() string { return e.Msg }

// FieldErrors is returned when any item is invalid (422). The whole batch
// is rejected so a client never has to guess which part was stored.
type FieldErrors []api.FieldError

func (e FieldErrors) Error() string { return fmt.Sprintf("%d invalid fields", len(e)) }

// ErrDeviceMismatch means the batch names a device other than the token's.
var ErrDeviceMismatch = fmt.Errorf("ingest: batch device does not match credentials")

// Validate checks a batch against the rules.
func Validate(b api.IngestBatch, r Rules) (Validated, error) {
	var out Validated
	if b.DeviceID != r.DeviceID {
		return out, ErrDeviceMismatch
	}
	if len(b.Samples) > api.MaxBatchSamples {
		return out, &LimitError{fmt.Sprintf("batch holds %d samples; the limit is %d", len(b.Samples), api.MaxBatchSamples)}
	}
	if len(b.HealthChecks) > api.MaxBatchHealthChecks {
		return out, &LimitError{fmt.Sprintf("batch holds %d health checks; the limit is %d", len(b.HealthChecks), api.MaxBatchHealthChecks)}
	}
	var errs FieldErrors
	add := func(field, format string, args ...any) {
		if len(errs) < 50 {
			errs = append(errs, api.FieldError{Field: field, Message: fmt.Sprintf(format, args...)})
		}
	}
	if !ids.IsUUID(b.BatchID) {
		add("batch_id", "must be a lower-case UUID")
	}
	if len(b.Samples) == 0 && len(b.HealthChecks) == 0 && b.Agent == nil {
		add("samples", "batch is empty")
	}
	checkTime := func(field string, t time.Time) {
		switch {
		case t.IsZero():
			add(field, "is required")
		case t.After(r.Now.Add(api.MaxFutureSkew)):
			add(field, "is more than %s in the future", api.MaxFutureSkew)
		case t.Before(r.Horizon):
			add(field, "is older than the retention horizon")
		}
	}
	for i, s := range b.Samples {
		p := fmt.Sprintf("samples[%d]", i)
		def, ok := r.Definitions[s.Name]
		if !ok {
			add(p+".name", "is not a defined metric")
			continue
		}
		if s.Unit != def.Unit {
			add(p+".unit", "must be %q for %s", def.Unit, s.Name)
		}
		switch {
		case math.IsNaN(s.Value) || math.IsInf(s.Value, 0):
			add(p+".value", "must be a finite number")
		case def.Min != nil && s.Value < *def.Min:
			add(p+".value", "must be at least %g", *def.Min)
		case def.Max != nil && s.Value > *def.Max:
			add(p+".value", "must be at most %g", *def.Max)
		}
		checkTime(p+".observed_at", s.ObservedAt)
		if s.Seq < 0 || s.Seq > maxSeq {
			add(p+".seq", "must be between 0 and 2^53-1")
		}
		labels, msg := validLabels(s.Labels)
		if msg != "" {
			add(p+".labels", "%s", msg)
		}
		out.Samples = append(out.Samples, store.SampleRow{
			Metric: s.Name, ObservedAt: s.ObservedAt.UTC(), Seq: s.Seq, Value: s.Value, LabelsJSON: labels,
		})
	}
	for i, c := range b.HealthChecks {
		p := fmt.Sprintf("health_checks[%d]", i)
		if !r.TargetIDs[c.TargetID] {
			// Same message whether the target is unknown or another device's.
			add(p+".target_id", "is not a target assigned to this device")
		}
		checkTime(p+".observed_at", c.ObservedAt)
		if c.Seq < 0 || c.Seq > maxSeq {
			add(p+".seq", "must be between 0 and 2^53-1")
		}
		if c.StatusCode != nil && (*c.StatusCode < 100 || *c.StatusCode > 599) {
			add(p+".status_code", "must be an HTTP status code")
		}
		if c.LatencyMS != nil && (*c.LatencyMS < 0 || *c.LatencyMS > 600000) {
			add(p+".latency_ms", "must be between 0 and 600000")
		}
		if !errorCodeRE.MatchString(c.Error) {
			add(p+".error", "must be a short lower-case category")
		}
		if c.Success && c.Error != "" {
			add(p+".error", "must be empty for a successful check")
		}
		out.Checks = append(out.Checks, store.CheckRow{
			ID: ids.NewUUID(), TargetID: c.TargetID, ObservedAt: c.ObservedAt.UTC(), Seq: c.Seq, Success: c.Success,
			StatusCode: c.StatusCode, LatencyMS: c.LatencyMS, Error: c.Error,
		})
	}
	if a := b.Agent; a != nil {
		if !printable(a.Version, 32) {
			add("agent.version", "must be at most 32 printable characters")
		}
		if !agentStateOK[a.State] {
			add("agent.state", "must be starting, healthy or degraded")
		}
		if a.BufferDepth < 0 || a.BufferDepth > 1_000_000 {
			add("agent.buffer_depth", "is out of range")
		}
		if a.DroppedSamples < 0 || a.SendErrors < 0 {
			add("agent", "counters must not be negative")
		}
		var started *time.Time
		if !a.StartedAt.IsZero() {
			if a.StartedAt.After(r.Now.Add(api.MaxFutureSkew)) {
				add("agent.started_at", "is in the future")
			}
			st := a.StartedAt.UTC()
			started = &st
		}
		out.Agent = &store.AgentStatus{
			BufferDepth: a.BufferDepth, DroppedSamples: a.DroppedSamples, SendErrors: a.SendErrors,
			AgentVersion: a.Version, ReportedState: a.State, StartedAt: started,
		}
	}
	if len(errs) > 0 {
		return Validated{}, errs
	}
	return out, nil
}

// validLabels checks label bounds and returns canonical JSON.
func validLabels(l map[string]string) (string, string) {
	if len(l) == 0 {
		return "{}", ""
	}
	if len(l) > api.MaxLabels {
		return "", fmt.Sprintf("at most %d labels are allowed", api.MaxLabels)
	}
	for k, v := range l {
		if !labelKeyRE.MatchString(k) {
			return "", "label keys must match ^[a-z][a-z0-9_.]{0,31}$"
		}
		if !printable(v, api.MaxLabelValueLen) {
			return "", fmt.Sprintf("label values must be at most %d printable characters", api.MaxLabelValueLen)
		}
	}
	b, _ := json.Marshal(l) // map keys are sorted: canonical
	return string(b), ""
}

func printable(s string, max int) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > max {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}
