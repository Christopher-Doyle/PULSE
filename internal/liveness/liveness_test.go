package liveness

import (
	"testing"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
)

func TestWindowIsThreePeriodsPlus15s(t *testing.T) {
	for period, want := range map[time.Duration]time.Duration{
		5 * time.Second:  30 * time.Second,
		10 * time.Second: 45 * time.Second,
		1 * time.Second:  18 * time.Second,
	} {
		if got := Window(period); got != want {
			t.Errorf("Window(%v) = %v, want %v", period, got, want)
		}
	}
}

func TestEffective(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	ago := func(s int) *time.Time { t := now.Add(-time.Duration(s) * time.Second); return &t }
	cases := []struct {
		name     string
		stored   string
		lastSeen *time.Time
		want     string
	}{
		{"never seen", api.StatusStarting, nil, api.StatusStarting},
		{"fresh healthy", api.StatusHealthy, ago(4), api.StatusHealthy},
		{"fresh degraded", api.StatusDegraded, ago(4), api.StatusDegraded},
		{"exactly at window is still online", api.StatusHealthy, ago(30), api.StatusHealthy},
		{"just past window", api.StatusHealthy, ago(31), api.StatusOffline},
		{"stored offline but heartbeat fresh", api.StatusOffline, ago(2), api.StatusHealthy},
	}
	for _, c := range cases {
		if got := Effective(c.stored, c.lastSeen, now, 5*time.Second); got != c.want {
			t.Errorf("%s: Effective = %s, want %s", c.name, got, c.want)
		}
	}
}

func TestFromReport(t *testing.T) {
	if FromReport(nil) != api.StatusHealthy {
		t.Error("nil report")
	}
	if FromReport(&api.AgentReport{State: "healthy", BufferDepth: 12}) != api.StatusDegraded {
		t.Error("buffering agent must be degraded")
	}
	if FromReport(&api.AgentReport{State: "degraded"}) != api.StatusDegraded {
		t.Error("self-reported degraded")
	}
	if FromReport(&api.AgentReport{State: "healthy"}) != api.StatusHealthy {
		t.Error("healthy agent")
	}
}

func TestHeartbeatAge(t *testing.T) {
	now := time.Unix(100, 0)
	if HeartbeatAge(nil, now) != nil {
		t.Fatal("never seen must have no age")
	}
	future := now.Add(time.Second)
	if *HeartbeatAge(&future, now) != 0 {
		t.Fatal("clock skew must not produce negative age")
	}
}
