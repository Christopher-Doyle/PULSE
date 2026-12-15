package api

import "time"

// SessionState is the response of the auth endpoints.
type SessionState struct {
	State     string `json:"state"`
	Username  string `json:"username,omitempty"`
	CSRFToken string `json:"csrf_token,omitempty"`
	ReadOnly  bool   `json:"read_only"`
	Demo      bool   `json:"demo"`
}

// Credentials is the body of setup and login.
type Credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// SetupRequest creates the owner on first run. SetupCode is the one-time
// code the server writes to setup-code.txt in its data directory.
type SetupRequest struct {
	Username  string `json:"username"`
	Password  string `json:"password"`
	SetupCode string `json:"setup_code"`
}

// LatestValue is a device's newest value of one metric.
type LatestValue struct {
	Value      float64   `json:"value"`
	Unit       string    `json:"unit"`
	ObservedAt time.Time `json:"observed_at"`
}

// AgentView is the agent's last self-report.
type AgentView struct {
	Version        string     `json:"version"`
	State          string     `json:"state"`
	BufferDepth    int        `json:"buffer_depth"`
	DroppedSamples int64      `json:"dropped_samples"`
	SendErrors     int64      `json:"send_errors"`
	StartedAt      *time.Time `json:"started_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// DeviceView is a device summary for the dashboard.
type DeviceView struct {
	ID                string                 `json:"id"`
	Label             string                 `json:"label"`
	Platform          string                 `json:"platform"`
	Status            string                 `json:"status"`
	LastSeen          *time.Time             `json:"last_seen"`
	HeartbeatAgeSec   *float64               `json:"heartbeat_age_sec"`
	LivenessWindowSec int                    `json:"liveness_window_sec"`
	SampleIntervalSec int                    `json:"sample_interval_sec"`
	Synthetic         bool                   `json:"synthetic"`
	Uptime24hPct      *float64               `json:"uptime_24h_pct"`
	ActiveAlerts      int                    `json:"active_alerts"`
	CreatedAt         time.Time              `json:"created_at"`
	Agent             *AgentView             `json:"agent"`
	Latest            map[string]LatestValue `json:"latest"`
}

// DevicePatch is the body of PATCH /api/v1/devices/{id}.
type DevicePatch struct {
	Label             *string `json:"label"`
	SampleIntervalSec *int    `json:"sample_interval_sec"`
}

// DeleteConfirm is the typed confirmation for destructive device deletion.
type DeleteConfirm struct {
	ConfirmLabel string `json:"confirm_label"`
}

// PurgeConfirm is the typed confirmation for purging all metric data.
type PurgeConfirm struct {
	Confirm string `json:"confirm"`
}

// RegistrationTokenView never includes the token value except at creation.
// RegistrationTokenRequest optionally binds a new registration token to an
// existing device, for re-registering that device's agent.
type RegistrationTokenRequest struct {
	DeviceID string `json:"device_id,omitempty"`
}

type RegistrationTokenView struct {
	ID        string     `json:"id"`
	Token     string     `json:"token,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	UsedAt    *time.Time `json:"used_at"`
	DeviceID  *string    `json:"device_id"`
	// ForDeviceID is set on a token that can only re-register that device.
	ForDeviceID *string `json:"for_device_id"`
}

// Point is one series value.
type Point struct {
	T     time.Time `json:"t"`
	Avg   float64   `json:"avg"`
	Min   float64   `json:"min"`
	Max   float64   `json:"max"`
	Count int64     `json:"count"`
}

// Interval is a time range.
type Interval struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// Annotation marks a range on a chart (for example CPU warm-up).
type Annotation struct {
	Kind string    `json:"kind"`
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// Series is the response of GET /api/v1/metrics/query.
type Series struct {
	DeviceID    string       `json:"device_id"`
	Metric      string       `json:"metric"`
	Unit        string       `json:"unit"`
	Resolution  string       `json:"resolution"`
	From        time.Time    `json:"from"`
	To          time.Time    `json:"to"`
	BucketSec   int          `json:"bucket_sec"`
	Synthetic   bool         `json:"synthetic"`
	Points      []Point      `json:"points"`
	Gaps        []Interval   `json:"gaps"`
	Annotations []Annotation `json:"annotations"`
}

// StorageView reports database usage.
type StorageView struct {
	DatabaseBytes  int64 `json:"database_bytes"`
	RawSamples     int64 `json:"raw_samples"`
	Rollups        int64 `json:"rollups"`
	HealthChecks   int64 `json:"health_checks"`
	ProjectedBytes int64 `json:"projected_bytes"`
	// Projection holds the bytes per unit of each retention setting.
	Projection    ProjectionRates `json:"projection"`
	QuotaExceeded bool            `json:"quota_exceeded"`
}

// ProjectionRates mirrors settings.Rates.
type ProjectionRates struct {
	PerRawHour   int64 `json:"per_raw_hour"`
	PerMinuteDay int64 `json:"per_minute_day"`
	PerHourDay   int64 `json:"per_hour_day"`
}

// SettingsView is the response of GET/PUT /api/v1/settings.
type SettingsView struct {
	RetentionRawHours        int         `json:"retention_raw_hours"`
	RetentionMinuteDays      int         `json:"retention_minute_days"`
	RetentionHourDays        int         `json:"retention_hour_days"`
	DiskQuotaMB              int         `json:"disk_quota_mb"`
	DefaultSampleIntervalSec int         `json:"default_sample_interval_sec"`
	ReadOnly                 bool        `json:"read_only"`
	Storage                  StorageView `json:"storage"`
}

// AlertRuleInput is the body of PUT /api/v1/alert-rules/{id}. Version is 0
// to create the rule, or the version being replaced. Omitted durations take
// the defaults (60 s, 30 s, 300 s); an explicit 0 means none.
type AlertRuleInput struct {
	Name             string  `json:"name"`
	DeviceID         *string `json:"device_id"`
	Metric           string  `json:"metric"`
	Op               string  `json:"op"`
	Threshold        float64 `json:"threshold"`
	DurationSec      *int    `json:"duration_sec"`
	ClearThreshold   float64 `json:"clear_threshold"`
	ClearDurationSec *int    `json:"clear_duration_sec"`
	CooldownSec      *int    `json:"cooldown_sec"`
	Enabled          *bool   `json:"enabled"`
	Version          int     `json:"version"`
}

// Alert rule defaults (spec PU-F05).
const (
	DefaultAlertDurationSec      = 60
	DefaultAlertClearDurationSec = 30
	DefaultAlertCooldownSec      = 300
)

// AlertRuleView is a stored rule with its readable sentence.
type AlertRuleView struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	DeviceID         *string   `json:"device_id"`
	Metric           string    `json:"metric"`
	Unit             string    `json:"unit"`
	Op               string    `json:"op"`
	Threshold        float64   `json:"threshold"`
	DurationSec      int       `json:"duration_sec"`
	ClearThreshold   float64   `json:"clear_threshold"`
	ClearDurationSec int       `json:"clear_duration_sec"`
	CooldownSec      int       `json:"cooldown_sec"`
	Enabled          bool      `json:"enabled"`
	Version          int       `json:"version"`
	Sentence         string    `json:"sentence"`
	OpenAlerts       int       `json:"open_alerts"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// AlertView is one alert. Metric, unit, thresholds and sentence come from
// the rule as it was when the alert fired.
type AlertView struct {
	ID             string     `json:"id"`
	RuleID         string     `json:"rule_id"`
	RuleName       string     `json:"rule_name"`
	DeviceID       string     `json:"device_id"`
	DeviceLabel    string     `json:"device_label"`
	Metric         string     `json:"metric"`
	Unit           string     `json:"unit"`
	Op             string     `json:"op"`
	Threshold      float64    `json:"threshold"`
	ClearThreshold float64    `json:"clear_threshold"`
	Sentence       string     `json:"sentence"`
	State          string     `json:"state"`
	StartedAt      time.Time  `json:"started_at"`
	FiredAt        *time.Time `json:"fired_at"`
	EndedAt        *time.Time `json:"ended_at"`
	LastObservedAt time.Time  `json:"last_observed_at"`
	LastValue      *float64   `json:"last_value"`
	PeakValue      *float64   `json:"peak_value"`
	AcknowledgedAt *time.Time `json:"acknowledged_at"`
	AcknowledgedBy *string    `json:"acknowledged_by"`
	Synthetic      bool       `json:"synthetic"`
}

// AlertEventView is one step on an alert's timeline.
type AlertEventView struct {
	From  string    `json:"from,omitempty"`
	To    string    `json:"to"`
	At    time.Time `json:"at"`
	Value *float64  `json:"value"`
}

// AlertDetail is an alert with its full timeline.
type AlertDetail struct {
	AlertView
	Events []AlertEventView `json:"events"`
}

// ServiceTargetInput is the body of PUT /api/v1/service-targets/{id}.
type ServiceTargetInput struct {
	DeviceID   string `json:"device_id"`
	Name       string `json:"name"`
	URL        string `json:"url"`
	Enabled    *bool  `json:"enabled"`
	TimeoutMS  *int   `json:"timeout_ms"`
	AllowLocal bool   `json:"allow_local"`
}

// Service-target defaults and limits.
const (
	DefaultTargetTimeoutMS = 3000
	MinTargetTimeoutMS     = 100
	MaxTargetTimeoutMS     = 10000
	MaxTargetURLLength     = 512
)

// HealthCheckView is one stored check result.
type HealthCheckView struct {
	ID         string    `json:"id"`
	TargetID   string    `json:"target_id"`
	ObservedAt time.Time `json:"observed_at"`
	Success    bool      `json:"success"`
	StatusCode *int      `json:"status_code"`
	LatencyMS  *int64    `json:"latency_ms"`
	Error      string    `json:"error"`
}

// ServiceTargetView is a target with its recent health.
type ServiceTargetView struct {
	ID                  string           `json:"id"`
	DeviceID            string           `json:"device_id"`
	DeviceLabel         string           `json:"device_label"`
	Name                string           `json:"name"`
	URL                 string           `json:"url"`
	Enabled             bool             `json:"enabled"`
	TimeoutMS           int              `json:"timeout_ms"`
	AllowLocal          bool             `json:"allow_local"`
	Synthetic           bool             `json:"synthetic"`
	ConsecutiveFailures int              `json:"consecutive_failures"`
	SuccessRate1h       *float64         `json:"success_rate_1h"`
	Checks1h            int              `json:"checks_1h"`
	Latest              *HealthCheckView `json:"latest"`
	UpdatedAt           time.Time        `json:"updated_at"`
}
