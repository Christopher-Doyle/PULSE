// Package alerts evaluates threshold rules against stored samples.
//
// The state machine in this file is pure: it takes a rule, the current state
// of one (rule, device) pair and an observation, and returns the next state
// with the transitions to record. Persistence and publishing live in
// service.go.
package alerts

import (
	"fmt"
	"time"
)

// Op is a comparison operator.
type Op string

// Supported operators.
const (
	OpGT Op = ">"
	OpGE Op = ">="
	OpLT Op = "<"
	OpLE Op = "<="
)

// Valid reports whether op is supported.
func (op Op) Valid() bool {
	switch op {
	case OpGT, OpGE, OpLT, OpLE:
		return true
	}
	return false
}

// upward is true for operators that alert on high values.
func (op Op) upward() bool { return op == OpGT || op == OpGE }

// Rule is the evaluated part of an alert rule.
type Rule struct {
	Op        Op
	Threshold float64
	// Duration is how long the threshold must be breached before firing.
	Duration time.Duration
	// ClearThreshold is the hysteresis level the value must pass back over.
	// For an upward rule it is at or below Threshold.
	ClearThreshold float64
	// ClearDuration is how long the value must stay clear to resolve.
	ClearDuration time.Duration
	// Cooldown is the minimum time after resolving before firing again.
	Cooldown time.Duration
}

// Validate checks the rule is coherent.
func (r Rule) Validate() error {
	if !r.Op.Valid() {
		return fmt.Errorf("unsupported operator %q", r.Op)
	}
	if r.Duration < 0 || r.ClearDuration < 0 || r.Cooldown < 0 {
		return fmt.Errorf("durations must not be negative")
	}
	if r.Op.upward() && r.ClearThreshold > r.Threshold {
		return fmt.Errorf("clear threshold must be at or below the threshold for %s", r.Op)
	}
	if !r.Op.upward() && r.ClearThreshold < r.Threshold {
		return fmt.Errorf("clear threshold must be at or above the threshold for %s", r.Op)
	}
	return nil
}

// Breached reports whether v violates the threshold.
func (r Rule) Breached(v float64) bool {
	switch r.Op {
	case OpGT:
		return v > r.Threshold
	case OpGE:
		return v >= r.Threshold
	case OpLT:
		return v < r.Threshold
	case OpLE:
		return v <= r.Threshold
	}
	return false
}

// Cleared reports whether v is back past the clear threshold. Values between
// the clear threshold and the threshold are neither: that band is the
// hysteresis that stops an alert flapping around a single level.
func (r Rule) Cleared(v float64) bool {
	if r.Op.upward() {
		return v < r.ClearThreshold
	}
	return v > r.ClearThreshold
}

// Phase is where one (rule, device) pair is in the cycle.
type Phase string

// Phases. OK has no open alert; the rest correspond to alert states.
const (
	PhaseOK         Phase = "ok"
	PhasePending    Phase = "pending"
	PhaseFiring     Phase = "firing"
	PhaseRecovering Phase = "recovering"
	// PhaseResolved only appears as a transition target; the pair itself
	// returns to OK.
	PhaseResolved Phase = "resolved"
)

// State is the durable evaluator state of one (rule, device) pair.
type State struct {
	Phase Phase
	// Since is when the current phase began (pending, firing or recovering).
	Since time.Time
	// StartedAt is when the breach that led to the open alert began.
	StartedAt time.Time
	// LastObservedAt guards against out-of-order samples.
	LastObservedAt time.Time
	// CooldownUntil blocks firing again until this time.
	CooldownUntil time.Time
	Peak          float64
	Last          float64
}

// Transition is one state change to record on the alert's timeline.
type Transition struct {
	From  Phase
	To    Phase
	At    time.Time
	Value float64
}

// Step applies one observation. Observations at or before the last one seen
// are ignored, so a resent batch cannot move the machine twice.
func Step(r Rule, s State, at time.Time, v float64) (State, []Transition) {
	if s.Phase == "" {
		s.Phase = PhaseOK
	}
	if !s.LastObservedAt.IsZero() && !at.After(s.LastObservedAt) {
		return s, nil
	}
	s.LastObservedAt = at
	s.Last = v
	var out []Transition
	move := func(to Phase) {
		out = append(out, Transition{From: s.Phase, To: to, At: at, Value: v})
		s.Phase = to
		s.Since = at
	}
	worse := func(v float64) bool {
		if r.Op.upward() {
			return v > s.Peak
		}
		return v < s.Peak
	}

	switch s.Phase {
	case PhaseOK:
		if !r.Breached(v) {
			return s, nil
		}
		s.StartedAt = at
		s.Peak = v
		move(PhasePending)
		s.tryFire(r, at, move)

	case PhasePending:
		if !r.Breached(v) {
			// The breach did not last; nothing fired, so nothing to record
			// beyond returning to OK.
			move(PhaseOK)
			s.StartedAt = time.Time{}
			return s, out
		}
		if worse(v) {
			s.Peak = v
		}
		s.tryFire(r, at, move)

	case PhaseFiring:
		if worse(v) {
			s.Peak = v
		}
		if r.Cleared(v) {
			move(PhaseRecovering)
			s.tryResolve(r, at, move)
		}

	case PhaseRecovering:
		if !r.Cleared(v) {
			if worse(v) {
				s.Peak = v
			}
			move(PhaseFiring)
			return s, out
		}
		s.tryResolve(r, at, move)
	}
	return s, out
}

// tryFire fires once the breach has lasted long enough and any cooldown from
// the previous alert has passed. A breach that is still held back by the
// cooldown stays pending.
func (s *State) tryFire(r Rule, at time.Time, move func(Phase)) {
	if at.Sub(s.StartedAt) < r.Duration {
		return
	}
	if at.Before(s.CooldownUntil) {
		return
	}
	move(PhaseFiring)
}

// tryResolve resolves once the value has stayed clear for ClearDuration.
func (s *State) tryResolve(r Rule, at time.Time, move func(Phase)) {
	if at.Sub(s.Since) < r.ClearDuration {
		return
	}
	move(PhaseResolved)
	s.Phase = PhaseOK
	s.CooldownUntil = at.Add(r.Cooldown)
	s.StartedAt = time.Time{}
}

// Sentence describes a rule in words, for the alert centre and logs, e.g.
// "cpu.utilisation > 90 for 60 s, clears < 75 for 30 s, cooldown 5 m".
func Sentence(metric string, r Rule, unit string) string {
	clearOp := "<"
	if !r.Op.upward() {
		clearOp = ">"
	}
	return fmt.Sprintf("%s %s %s for %s, clears %s %s for %s, cooldown %s",
		metric, r.Op, num(r.Threshold, unit), dur(r.Duration), clearOp, num(r.ClearThreshold, unit), dur(r.ClearDuration), dur(r.Cooldown))
}

func num(v float64, unit string) string {
	s := fmt.Sprintf("%g", v)
	if unit == "percent" {
		return s + " %"
	}
	return s
}

func dur(d time.Duration) string {
	switch {
	case d == 0:
		return "0 s"
	case d%time.Hour == 0:
		return fmt.Sprintf("%d h", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%d m", d/time.Minute)
	default:
		return fmt.Sprintf("%d s", d/time.Second)
	}
}
