// Package liveness implements the device state rules: a device is offline
// when no accepted heartbeat arrived within 3 × sample period + 15 s, and
// degraded while its agent reports buffering or errors.
package liveness

import (
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
)

// Window is how long a device may stay silent before it is offline.
func Window(samplePeriod time.Duration) time.Duration {
	return 3*samplePeriod + 15*time.Second
}

// FromReport derives the status implied by an accepted heartbeat. An agent
// that is buffering (backlog left after this batch) or says it is degraded
// is degraded; otherwise healthy. Without a report the device is healthy:
// it delivered data.
func FromReport(r *api.AgentReport) string {
	if r == nil {
		return api.StatusHealthy
	}
	if r.State == api.StatusDegraded || r.BufferDepth > 0 {
		return api.StatusDegraded
	}
	return api.StatusHealthy
}

// Effective returns the status to show now. A device never seen is
// starting; one silent beyond the window is offline regardless of what was
// stored; otherwise the stored status stands.
func Effective(stored string, lastSeen *time.Time, now time.Time, samplePeriod time.Duration) string {
	if lastSeen == nil {
		return api.StatusStarting
	}
	if now.Sub(*lastSeen) > Window(samplePeriod) {
		return api.StatusOffline
	}
	if stored == api.StatusOffline || stored == api.StatusStarting || stored == "" {
		// A heartbeat inside the window supersedes a stale stored status.
		return api.StatusHealthy
	}
	return stored
}

// HeartbeatAge is the time since the last heartbeat, or nil if never seen.
func HeartbeatAge(lastSeen *time.Time, now time.Time) *time.Duration {
	if lastSeen == nil {
		return nil
	}
	d := now.Sub(*lastSeen)
	if d < 0 {
		d = 0
	}
	return &d
}
