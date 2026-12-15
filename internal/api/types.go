// Package api defines the JSON wire types shared by the server, the agent and
// the synthetic demo source. The HTTP contract is documented in
// docs/api/openapi.yaml; these types are its Go representation.
package api

import "time"

// Batch limits shared by the agent and the ingest validator.
const (
	// MaxBatchSamples is the largest number of samples one ingest batch may hold.
	MaxBatchSamples = 100
	// MaxBatchHealthChecks bounds health-check results carried in one batch.
	MaxBatchHealthChecks = 50
	// MaxIngestBodyBytes caps the request body of POST /api/v1/ingest.
	MaxIngestBodyBytes = 256 << 10
	// MaxLabels is the largest number of labels one sample may carry.
	MaxLabels = 8
	// MaxLabelKeyLen and MaxLabelValueLen bound label sizes.
	MaxLabelKeyLen   = 32
	MaxLabelValueLen = 64
	// MaxFutureSkew is how far in the future observed_at may be.
	MaxFutureSkew = 2 * time.Minute
	// ProbeInterval is how often an agent runs each service check.
	ProbeInterval = 30 * time.Second
)

// Sample is one numeric observation of a metric.
type Sample struct {
	Name       string            `json:"name"`
	Value      float64           `json:"value"`
	Unit       string            `json:"unit"`
	ObservedAt time.Time         `json:"observed_at"`
	Seq        int64             `json:"seq"`
	Labels     map[string]string `json:"labels,omitempty"`
}

// HealthCheckResult is the outcome of one HTTP health probe run by an agent.
type HealthCheckResult struct {
	TargetID   string    `json:"target_id"`
	ObservedAt time.Time `json:"observed_at"`
	Seq        int64     `json:"seq"`
	Success    bool      `json:"success"`
	StatusCode *int      `json:"status_code,omitempty"`
	LatencyMS  *int64    `json:"latency_ms,omitempty"`
	// Error is a short category such as "timeout", "refused" or "blocked".
	Error string `json:"error,omitempty"`
}

// AgentReport carries the agent's self-reported state; every accepted batch
// also counts as a heartbeat.
type AgentReport struct {
	Version string `json:"version"`
	State   string `json:"state"`
	// BufferDepth is the number of samples still queued on the agent once
	// this batch is accepted; above zero the agent is catching up.
	BufferDepth    int       `json:"buffer_depth"`
	DroppedSamples int64     `json:"dropped_samples"`
	SendErrors     int64     `json:"send_errors"`
	StartedAt      time.Time `json:"started_at"`
}

// IngestBatch is the body of POST /api/v1/ingest.
type IngestBatch struct {
	DeviceID     string              `json:"device_id"`
	BatchID      string              `json:"batch_id"`
	Agent        *AgentReport        `json:"agent,omitempty"`
	Samples      []Sample            `json:"samples"`
	HealthChecks []HealthCheckResult `json:"health_checks,omitempty"`
}

// IngestResult is the 202 response of POST /api/v1/ingest.
type IngestResult struct {
	Accepted   int `json:"accepted"`
	Duplicates int `json:"duplicates"`
	// ConfigVersion identifies the agent's current settings; when it differs
	// from the version the agent last read, the agent fetches them again.
	ConfigVersion string `json:"config_version,omitempty"`
}

// RegisterRequest is the body of POST /api/v1/devices/register.
type RegisterRequest struct {
	RegistrationToken string `json:"registration_token"`
	Label             string `json:"label"`
	Platform          string `json:"platform"`
	AgentVersion      string `json:"agent_version"`
	// ReplaceDeviceID rotates the token of an existing device instead of
	// creating a new one, keeping its history.
	ReplaceDeviceID string `json:"replace_device_id,omitempty"`
}

// RegisterResponse is returned once; the agent token is never shown again.
type RegisterResponse struct {
	DeviceID   string `json:"device_id"`
	AgentToken string `json:"agent_token"`
}

// ProbeTarget is a health-check target delivered to an agent.
type ProbeTarget struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	URL        string `json:"url"`
	TimeoutMS  int    `json:"timeout_ms"`
	AllowLocal bool   `json:"allow_local"`
}

// AgentConfig is the response of GET /api/v1/agent/config.
type AgentConfig struct {
	DeviceID          string        `json:"device_id"`
	SampleIntervalSec int           `json:"sample_interval_sec"`
	Targets           []ProbeTarget `json:"targets"`
	ServerTime        time.Time     `json:"server_time"`
	// Version changes whenever the interval or targets change.
	Version string `json:"config_version"`
}

// Device status values stored by the server.
const (
	StatusStarting = "starting"
	StatusHealthy  = "healthy"
	StatusDegraded = "degraded"
	StatusOffline  = "offline"
)

// Alert states.
const (
	AlertPending    = "pending"
	AlertFiring     = "firing"
	AlertRecovering = "recovering"
	AlertResolved   = "resolved"
)

// Query resolutions.
const (
	ResolutionRaw    = "raw"
	ResolutionMinute = "1m"
	ResolutionHour   = "1h"
)

// Event is one record on the live event stream (GET /api/v1/live).
type Event struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	OccurredAt time.Time `json:"occurred_at"`
	ResourceID string    `json:"resource_id"`
	Payload    any       `json:"payload"`
}

// Live event types.
const (
	EventSamples      = "samples"
	EventDeviceStatus = "device.status"
	EventAlert        = "alert.transition"
	EventHealthCheck  = "health.check"
	EventResync       = "resync"
)
