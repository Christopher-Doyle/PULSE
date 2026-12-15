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
type RegistrationTokenView struct {
	ID        string     `json:"id"`
	Token     string     `json:"token,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	UsedAt    *time.Time `json:"used_at"`
	DeviceID  *string    `json:"device_id"`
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
