package alerts

import (
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

// cpuRule is the demo rule: > 90 for 60 s, clears < 75 for 30 s, cooldown 5 m.
var cpuRule = Rule{Op: OpGT, Threshold: 90, Duration: 60 * time.Second, ClearThreshold: 75, ClearDuration: 30 * time.Second, Cooldown: 5 * time.Minute}

type obs struct {
	sec float64
	v   float64
}

// run feeds observations and returns every transition as "from>to@sec".
func run(t *testing.T, r Rule, in []obs) (State, []string) {
	t.Helper()
	var s State
	var got []string
	for _, o := range in {
		at := t0.Add(time.Duration(o.sec * float64(time.Second)))
		var tr []Transition
		s, tr = Step(r, s, at, o.v)
		for _, x := range tr {
			got = append(got, string(x.From)+">"+string(x.To)+"@"+offset(x.At.Sub(t0)))
		}
	}
	return s, got
}

// offset prints 0 as "", 60s as "1m" and 90s as "1m30s".
func offset(d time.Duration) string {
	if d == 0 {
		return ""
	}
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		return strings.TrimSuffix(s, "0s")
	}
	return s
}

// series builds observations every step seconds from start with the values given.
func series(start, step float64, vs ...float64) []obs {
	out := make([]obs, len(vs))
	for i, v := range vs {
		out[i] = obs{start + float64(i)*step, v}
	}
	return out
}

func cat(parts ...[]obs) []obs {
	var out []obs
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func TestStepTransitions(t *testing.T) {
	cases := []struct {
		name  string
		rule  Rule
		in    []obs
		want  []string
		phase Phase
	}{
		{
			name:  "below threshold stays quiet",
			rule:  cpuRule,
			in:    series(0, 5, 50, 89.9, 90, 60),
			phase: PhaseOK,
		},
		{
			name:  "short breach never fires",
			rule:  cpuRule,
			in:    series(0, 5, 95, 95, 95, 80),
			want:  []string{"ok>pending@", "pending>ok@15s"},
			phase: PhaseOK,
		},
		{
			name:  "sustained breach fires once at the duration",
			rule:  cpuRule,
			in:    series(0, 15, 95, 95, 95, 95, 95, 95, 96),
			want:  []string{"ok>pending@", "pending>firing@1m"},
			phase: PhaseFiring,
		},
		{
			name: "value in the hysteresis band keeps it firing",
			rule: cpuRule,
			in:   cat(series(0, 30, 95, 95, 95), series(90, 30, 80, 85, 76)),
			want: []string{"ok>pending@", "pending>firing@1m"},
			// 76 is below the threshold but not below the clear level.
			phase: PhaseFiring,
		},
		{
			name:  "clears only after staying below the clear level",
			rule:  cpuRule,
			in:    cat(series(0, 30, 95, 95, 95), series(90, 10, 70, 70, 70, 70)),
			want:  []string{"ok>pending@", "pending>firing@1m", "firing>recovering@1m30s", "recovering>resolved@2m"},
			phase: PhaseOK,
		},
		{
			name:  "relapse during recovery returns to firing",
			rule:  cpuRule,
			in:    cat(series(0, 30, 95, 95, 95), series(90, 10, 70, 80)),
			want:  []string{"ok>pending@", "pending>firing@1m", "firing>recovering@1m30s", "recovering>firing@1m40s"},
			phase: PhaseFiring,
		},
		{
			name: "cooldown holds a new breach in pending",
			rule: cpuRule,
			in: cat(
				series(0, 30, 95, 95, 95),       // fires at 60 s
				series(90, 30, 70, 70),          // resolves at 120 s, cooldown until 420 s
				series(150, 60, 95, 95, 95, 95), // breach from 150 s: due at 210 s, held
				series(390, 30, 95, 95),         // still held at 390 s, fires at 420 s
			),
			want: []string{
				"ok>pending@", "pending>firing@1m", "firing>recovering@1m30s", "recovering>resolved@2m",
				"ok>pending@2m30s", "pending>firing@7m",
			},
			phase: PhaseFiring,
		},
		{
			name:  "zero durations fire and resolve on a single sample",
			rule:  Rule{Op: OpGE, Threshold: 90, ClearThreshold: 90},
			in:    series(0, 5, 90, 89),
			want:  []string{"ok>pending@", "pending>firing@", "firing>recovering@5s", "recovering>resolved@5s"},
			phase: PhaseOK,
		},
		{
			name:  "downward rule alerts on low values",
			rule:  Rule{Op: OpLT, Threshold: 10, Duration: 10 * time.Second, ClearThreshold: 20, ClearDuration: 10 * time.Second},
			in:    series(0, 10, 50, 5, 3, 15, 25, 30),
			want:  []string{"ok>pending@10s", "pending>firing@20s", "firing>recovering@40s", "recovering>resolved@50s"},
			phase: PhaseOK,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, got := run(t, tc.rule, tc.in)
			if strings.Join(got, " ") != strings.Join(tc.want, " ") {
				t.Fatalf("transitions\n got  %v\n want %v", got, tc.want)
			}
			if s.Phase != tc.phase {
				t.Fatalf("phase = %s, want %s", s.Phase, tc.phase)
			}
		})
	}
}

func TestStepIgnoresReplayedAndOldSamples(t *testing.T) {
	s, _ := run(t, cpuRule, series(0, 30, 95, 95, 95))
	if s.Phase != PhaseFiring {
		t.Fatalf("phase = %s", s.Phase)
	}
	for _, at := range []time.Time{t0.Add(60 * time.Second), t0.Add(10 * time.Second)} {
		next, tr := Step(cpuRule, s, at, 10)
		if len(tr) != 0 || next != s {
			t.Fatalf("old sample at %v changed state: %v", at.Sub(t0), tr)
		}
	}
}

func TestPeakTracksWorstValue(t *testing.T) {
	s, _ := run(t, cpuRule, series(0, 30, 95, 99, 93, 97))
	if s.Peak != 99 || s.Last != 97 {
		t.Fatalf("peak %v last %v", s.Peak, s.Last)
	}
	low, _ := run(t, Rule{Op: OpLT, Threshold: 10, ClearThreshold: 20}, series(0, 10, 5, 2, 8))
	if low.Peak != 2 {
		t.Fatalf("downward peak = %v, want 2", low.Peak)
	}
}

func TestValidate(t *testing.T) {
	bad := []Rule{
		{Op: "=", Threshold: 1, ClearThreshold: 1},
		{Op: OpGT, Threshold: 90, ClearThreshold: 95},
		{Op: OpLT, Threshold: 10, ClearThreshold: 5},
		{Op: OpGT, Threshold: 90, ClearThreshold: 80, Duration: -time.Second},
	}
	for _, r := range bad {
		if r.Validate() == nil {
			t.Errorf("rule %+v accepted", r)
		}
	}
	if err := cpuRule.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestSentence(t *testing.T) {
	got := Sentence("cpu.utilisation", cpuRule, "percent")
	want := "cpu.utilisation > 90 % for 1 m, clears < 75 % for 30 s, cooldown 5 m"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}
