package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/httpx"
	"github.com/Christopher-Doyle/PULSE/internal/ids"
	"github.com/Christopher-Doyle/PULSE/internal/store"
)

// Publisher sends live events (implemented by the stream hub).
type Publisher interface {
	Publish(typ, resourceID string, payload any) api.Event
}

// snapshot is the rule as stored on an alert when it fires, so the alert
// stays explainable after the rule is edited or deleted.
type snapshot struct {
	Name             string  `json:"name"`
	Metric           string  `json:"metric"`
	Unit             string  `json:"unit"`
	Op               string  `json:"op"`
	Threshold        float64 `json:"threshold"`
	DurationSec      int     `json:"duration_sec"`
	ClearThreshold   float64 `json:"clear_threshold"`
	ClearDurationSec int     `json:"clear_duration_sec"`
	CooldownSec      int     `json:"cooldown_sec"`
	Sentence         string  `json:"sentence"`
}

type compiled struct {
	row  store.AlertRule
	rule Rule
	snap snapshot
}

type key struct{ rule, device string }

type entry struct {
	state   State
	alertID string
	// pendingValue is the value that started the current breach; it is
	// only known in memory, so a pending event after a restart has none.
	pendingValue *float64
}

// Service evaluates rules on every stored batch and serves the alert API.
// It implements ingest.Observer.
type Service struct {
	st  *store.Store
	pub Publisher
	log *slog.Logger
	now func() time.Time

	mu     sync.Mutex
	rules  []compiled
	units  map[string]string
	states map[key]*entry
}

// New loads rules and evaluator state from the store.
func New(ctx context.Context, st *store.Store, pub Publisher, log *slog.Logger, now func() time.Time) (*Service, error) {
	s := &Service{st: st, pub: pub, log: log, now: now}
	if err := s.reload(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Service) reload(ctx context.Context) error {
	defs, err := s.st.MetricDefinitions(ctx)
	if err != nil {
		return err
	}
	units := make(map[string]string, len(defs))
	for _, d := range defs {
		units[d.Name] = d.Unit
	}
	rows, err := s.st.ListAlertRules(ctx)
	if err != nil {
		return err
	}
	saved, err := s.st.LoadRuleStates(ctx)
	if err != nil {
		return err
	}
	rules := make([]compiled, 0, len(rows))
	for _, r := range rows {
		rules = append(rules, compile(r, units[r.Metric]))
	}
	states := make(map[key]*entry, len(saved))
	for _, rs := range saved {
		e := &entry{state: State{Phase: Phase(rs.Phase)}}
		e.state.Since = deref(rs.PhaseSince)
		e.state.StartedAt = deref(rs.StartedAt)
		e.state.LastObservedAt = deref(rs.LastObservedAt)
		e.state.CooldownUntil = deref(rs.CooldownUntil)
		if rs.Peak != nil {
			e.state.Peak = *rs.Peak
		}
		if rs.Last != nil {
			e.state.Last = *rs.Last
		}
		if rs.AlertID != nil {
			e.alertID = *rs.AlertID
		}
		states[key{rs.RuleID, rs.DeviceID}] = e
	}
	s.mu.Lock()
	s.units, s.rules, s.states = units, rules, states
	s.mu.Unlock()
	return nil
}

func compile(r store.AlertRule, unit string) compiled {
	rule := Rule{
		Op: Op(r.Op), Threshold: r.Threshold, Duration: time.Duration(r.DurationSec) * time.Second,
		ClearThreshold: r.ClearThreshold, ClearDuration: time.Duration(r.ClearDurationSec) * time.Second,
		Cooldown: time.Duration(r.CooldownSec) * time.Second,
	}
	return compiled{row: r, rule: rule, snap: snapshot{
		Name: r.Name, Metric: r.Metric, Unit: unit, Op: r.Op, Threshold: r.Threshold, DurationSec: r.DurationSec,
		ClearThreshold: r.ClearThreshold, ClearDurationSec: r.ClearDurationSec, CooldownSec: r.CooldownSec,
		Sentence: Sentence(r.Metric, rule, unit),
	}}
}

func deref(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

func ptr[T any](v T) *T { return &v }

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// BatchStored evaluates every enabled rule that matches the device against
// the batch's new samples, in time order, persists the outcome in one
// transaction and then publishes the transitions.
func (s *Service) BatchStored(ctx context.Context, dev store.Device, res store.BatchResult, _, _ string) {
	if len(res.NewSamples) == 0 {
		return
	}
	samples := slices.Clone(res.NewSamples)
	slices.SortStableFunc(samples, func(a, b store.SampleRow) int { return a.ObservedAt.Compare(b.ObservedAt) })

	s.mu.Lock()
	defer s.mu.Unlock()

	var changes []store.AlertChange
	var publish []api.AlertView
	for _, c := range s.rules {
		if !c.row.Enabled || (c.row.DeviceID != nil && *c.row.DeviceID != dev.ID) {
			continue
		}
		k := key{c.row.ID, dev.ID}
		prev, ok := s.states[k]
		if !ok {
			prev = &entry{state: State{Phase: PhaseOK}}
		}
		e := *prev
		var alert *store.Alert
		insert := false
		var events []store.AlertEvent
		touched := false
		for _, smp := range samples {
			if smp.Metric != c.row.Metric {
				continue
			}
			next, trs := Step(c.rule, e.state, smp.ObservedAt, smp.Value)
			if next.LastObservedAt.Equal(e.state.LastObservedAt) {
				continue // old or replayed sample
			}
			touched = true
			for _, tr := range trs {
				switch {
				case tr.To == PhasePending:
					e.pendingValue = ptr(tr.Value)
				case tr.From == PhasePending && tr.To == PhaseOK:
					e.pendingValue = nil
				case tr.To == PhaseFiring && tr.From == PhasePending:
					snap, _ := json.Marshal(c.snap)
					e.alertID = ids.NewUUID()
					alert = &store.Alert{ID: e.alertID, RuleID: c.row.ID, DeviceID: dev.ID, State: string(PhaseFiring),
						StartedAt: next.StartedAt, FiredAt: ptr(tr.At), RuleSnapshot: string(snap)}
					insert = true
					events = append(events, store.AlertEvent{To: string(PhasePending), At: next.StartedAt, Value: e.pendingValue},
						store.AlertEvent{From: string(PhasePending), To: string(PhaseFiring), At: tr.At, Value: ptr(tr.Value)})
					e.pendingValue = nil
				default:
					// firing <-> recovering, recovering -> resolved
					if e.alertID == "" {
						continue
					}
					if alert == nil {
						a, err := s.st.GetAlert(ctx, e.alertID)
						if err != nil {
							s.log.WarnContext(ctx, "alert missing for open rule state", "alert_id", e.alertID, "err", err)
							e.alertID = ""
							continue
						}
						alert = &a
					}
					alert.State = string(tr.To)
					events = append(events, store.AlertEvent{From: string(tr.From), To: string(tr.To), At: tr.At, Value: ptr(tr.Value)})
					if tr.To == PhaseResolved {
						alert.EndedAt = ptr(tr.At)
					}
				}
			}
			if alert != nil {
				alert.LastObservedAt = smp.ObservedAt
				alert.LastValue = ptr(smp.Value)
				if alert.EndedAt == nil {
					alert.PeakValue = ptr(next.Peak)
				}
				if alert.State == string(PhaseResolved) {
					// Later samples in this batch belong to a new cycle.
					e.state = next
					e.alertID = ""
					changes = append(changes, s.change(c, dev.ID, e, alert, insert, events))
					publish = append(publish, s.view(*alert, dev, c.snap))
					alert, insert, events = nil, false, nil
					continue
				}
			}
			e.state = next
		}
		if !touched {
			continue
		}
		changes = append(changes, s.change(c, dev.ID, e, alert, insert, events))
		if alert != nil {
			publish = append(publish, s.view(*alert, dev, c.snap))
		}
		s.states[k] = &e
	}
	if len(changes) == 0 {
		return
	}
	if err := s.st.ApplyAlertChanges(ctx, changes); err != nil {
		s.log.ErrorContext(ctx, "storing alert evaluation failed", "device_id", dev.ID, "err", err)
		// Memory must match the database; reload what was last stored.
		s.mu.Unlock()
		if rerr := s.reload(ctx); rerr != nil {
			s.log.ErrorContext(ctx, "reloading alert state failed", "err", rerr)
		}
		s.mu.Lock()
		return
	}
	for _, v := range publish {
		if s.pub != nil {
			s.pub.Publish(api.EventAlert, v.ID, v)
		}
		s.log.InfoContext(ctx, "alert transition", "alert_id", v.ID, "device_id", v.DeviceID, "state", v.State, "rule", v.Sentence)
	}
}

func (s *Service) change(c compiled, deviceID string, e entry, a *store.Alert, insert bool, events []store.AlertEvent) store.AlertChange {
	st := e.state
	rs := store.RuleState{RuleID: c.row.ID, DeviceID: deviceID, Phase: string(st.Phase),
		PhaseSince: timePtr(st.Since), StartedAt: timePtr(st.StartedAt), LastObservedAt: timePtr(st.LastObservedAt),
		CooldownUntil: timePtr(st.CooldownUntil), Peak: ptr(st.Peak), Last: ptr(st.Last)}
	if st.Phase == PhaseOK {
		rs.PhaseSince, rs.StartedAt = nil, nil
	}
	if e.alertID != "" {
		rs.AlertID = ptr(e.alertID)
	}
	var alert *store.Alert
	if a != nil {
		cp := *a
		alert = &cp
	}
	return store.AlertChange{State: rs, Alert: alert, Insert: insert, Events: events}
}

func (s *Service) view(a store.Alert, dev store.Device, snap snapshot) api.AlertView {
	a.DeviceLabel, a.DeviceSynthetic = dev.Label, dev.Synthetic
	return toView(a, snap)
}

func toView(a store.Alert, snap snapshot) api.AlertView {
	return api.AlertView{
		ID: a.ID, RuleID: a.RuleID, RuleName: snap.Name, DeviceID: a.DeviceID, DeviceLabel: a.DeviceLabel,
		Metric: snap.Metric, Unit: snap.Unit, Op: snap.Op, Threshold: snap.Threshold, ClearThreshold: snap.ClearThreshold,
		Sentence: snap.Sentence, State: a.State, StartedAt: a.StartedAt, FiredAt: a.FiredAt, EndedAt: a.EndedAt,
		LastObservedAt: a.LastObservedAt, LastValue: a.LastValue, PeakValue: a.PeakValue,
		AcknowledgedAt: a.AcknowledgedAt, AcknowledgedBy: a.AcknowledgedBy, Synthetic: a.DeviceSynthetic,
	}
}

func parseSnapshot(raw string) snapshot {
	var snap snapshot
	_ = json.Unmarshal([]byte(raw), &snap)
	return snap
}

// ActiveCounts returns firing or recovering alerts per device.
func (s *Service) ActiveCounts(ctx context.Context) (map[string]int, error) {
	return s.st.ActiveAlertCounts(ctx)
}

// Active returns the open alerts for the overview.
func (s *Service) Active(ctx context.Context) ([]api.AlertView, error) {
	return s.List(ctx, store.AlertFilter{States: []string{api.AlertFiring, api.AlertRecovering}})
}

// List returns alerts matching the filter.
func (s *Service) List(ctx context.Context, f store.AlertFilter) ([]api.AlertView, error) {
	rows, err := s.st.ListAlerts(ctx, f)
	if err != nil {
		return nil, err
	}
	out := make([]api.AlertView, 0, len(rows))
	for _, a := range rows {
		out = append(out, toView(a, parseSnapshot(a.RuleSnapshot)))
	}
	return out, nil
}

var errAlertNotFound = httpx.Errorf(http.StatusNotFound, api.CodeNotFound, "alert not found")
var errRuleNotFound = httpx.Errorf(http.StatusNotFound, api.CodeNotFound, "alert rule not found")

// Get returns one alert with its timeline.
func (s *Service) Get(ctx context.Context, id string) (api.AlertDetail, error) {
	a, err := s.st.GetAlert(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return api.AlertDetail{}, errAlertNotFound
	}
	if err != nil {
		return api.AlertDetail{}, err
	}
	evs, err := s.st.AlertEvents(ctx, id)
	if err != nil {
		return api.AlertDetail{}, err
	}
	d := api.AlertDetail{AlertView: toView(a, parseSnapshot(a.RuleSnapshot)), Events: make([]api.AlertEventView, 0, len(evs))}
	for _, e := range evs {
		d.Events = append(d.Events, api.AlertEventView{From: e.From, To: e.To, At: e.At, Value: e.Value})
	}
	return d, nil
}

// Acknowledge records who acknowledged an alert and publishes the change.
func (s *Service) Acknowledge(ctx context.Context, id, by string) (api.AlertView, error) {
	a, err := s.st.AcknowledgeAlert(ctx, id, by, s.now())
	if errors.Is(err, store.ErrNotFound) {
		return api.AlertView{}, errAlertNotFound
	}
	if err != nil {
		return api.AlertView{}, err
	}
	v := toView(a, parseSnapshot(a.RuleSnapshot))
	if s.pub != nil {
		s.pub.Publish(api.EventAlert, v.ID, v)
	}
	return v, nil
}

// Rules returns every rule with its sentence and open alert count.
func (s *Service) Rules(ctx context.Context) ([]api.AlertRuleView, error) {
	open, err := s.st.ListAlerts(ctx, store.AlertFilter{States: []string{api.AlertFiring, api.AlertRecovering}, Limit: 500})
	if err != nil {
		return nil, err
	}
	perRule := map[string]int{}
	for _, a := range open {
		perRule[a.RuleID]++
	}
	s.mu.Lock()
	rules := slices.Clone(s.rules)
	s.mu.Unlock()
	out := make([]api.AlertRuleView, 0, len(rules))
	for _, c := range rules {
		out = append(out, ruleView(c, perRule[c.row.ID]))
	}
	return out, nil
}

func ruleView(c compiled, open int) api.AlertRuleView {
	r := c.row
	return api.AlertRuleView{
		ID: r.ID, Name: r.Name, DeviceID: r.DeviceID, Metric: r.Metric, Unit: c.snap.Unit, Op: r.Op,
		Threshold: r.Threshold, DurationSec: r.DurationSec, ClearThreshold: r.ClearThreshold,
		ClearDurationSec: r.ClearDurationSec, CooldownSec: r.CooldownSec, Enabled: r.Enabled, Version: r.Version,
		Sentence: c.snap.Sentence, OpenAlerts: open, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

const maxRuleSec = 86400

// PutRule validates and stores a rule, then reloads the evaluator.
func (s *Service) PutRule(ctx context.Context, id string, in api.AlertRuleInput) (api.AlertRuleView, bool, error) {
	if !ids.IsUUID(id) {
		return api.AlertRuleView{}, false, errRuleNotFound
	}
	s.mu.Lock()
	unit, known := s.units[in.Metric]
	s.mu.Unlock()
	in.Name = strings.TrimSpace(in.Name)
	orDefault := func(p *int, d int) int {
		if p == nil {
			return d
		}
		return *p
	}
	durationSec := orDefault(in.DurationSec, api.DefaultAlertDurationSec)
	clearSec := orDefault(in.ClearDurationSec, api.DefaultAlertClearDurationSec)
	cooldownSec := orDefault(in.CooldownSec, api.DefaultAlertCooldownSec)
	var fe []api.FieldError
	bad := func(field, msg string) { fe = append(fe, api.FieldError{Field: field, Message: msg}) }
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 64 {
		bad("name", "must be 1 to 64 characters")
	}
	if !known {
		bad("metric", "must be a defined metric")
	}
	rule := Rule{Op: Op(in.Op), Threshold: in.Threshold, Duration: time.Duration(durationSec) * time.Second,
		ClearThreshold: in.ClearThreshold, ClearDuration: time.Duration(clearSec) * time.Second,
		Cooldown: time.Duration(cooldownSec) * time.Second}
	if !rule.Op.Valid() {
		bad("op", "must be one of >, >=, <, <=")
	} else if err := rule.Validate(); err != nil {
		bad("clear_threshold", err.Error())
	}
	for field, v := range map[string]int{"duration_sec": durationSec, "clear_duration_sec": clearSec, "cooldown_sec": cooldownSec} {
		if v < 0 || v > maxRuleSec {
			bad(field, fmt.Sprintf("must be between 0 and %d seconds", maxRuleSec))
		}
	}
	if unit == "percent" {
		for field, v := range map[string]float64{"threshold": in.Threshold, "clear_threshold": in.ClearThreshold} {
			if v < 0 || v > 100 {
				bad(field, "must be between 0 and 100 for a percentage")
			}
		}
	}
	if in.DeviceID != nil && !ids.IsUUID(*in.DeviceID) {
		bad("device_id", "must be a device ID or null for every device")
	}
	if in.Version < 0 {
		bad("version", "must be 0 to create or the current version to update")
	}
	if len(fe) > 0 {
		slices.SortFunc(fe, func(a, b api.FieldError) int { return strings.Compare(a.Field, b.Field) })
		return api.AlertRuleView{}, false, httpx.Validation(fe...)
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	row := store.AlertRule{ID: id, Name: in.Name, DeviceID: in.DeviceID, Metric: in.Metric, Op: in.Op,
		Threshold: in.Threshold, DurationSec: durationSec, ClearThreshold: in.ClearThreshold,
		ClearDurationSec: clearSec, CooldownSec: cooldownSec, Enabled: enabled}
	saved, err := s.st.PutAlertRule(ctx, row, in.Version, s.now())
	switch {
	case errors.Is(err, store.ErrConflict):
		return api.AlertRuleView{}, false, httpx.Errorf(http.StatusConflict, api.CodeConflict,
			"the rule was changed elsewhere; reload it and apply your edit again")
	case errors.Is(err, store.ErrNotFound) && in.Version != 0:
		return api.AlertRuleView{}, false, errRuleNotFound
	case errors.Is(err, store.ErrNotFound):
		return api.AlertRuleView{}, false, httpx.Validation(api.FieldError{Field: "device_id", Message: "no such device"})
	case err != nil:
		return api.AlertRuleView{}, false, err
	}
	if err := s.reload(ctx); err != nil {
		return api.AlertRuleView{}, false, err
	}
	return ruleView(compile(saved, unit), 0), in.Version == 0, nil
}

// DeleteRule removes a rule, its state and its alerts.
func (s *Service) DeleteRule(ctx context.Context, id string) error {
	err := s.st.DeleteAlertRule(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return errRuleNotFound
	}
	if err != nil {
		return err
	}
	return s.reload(ctx)
}
