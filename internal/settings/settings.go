// Package settings merges environment defaults with owner overrides stored
// in the database and projects steady-state disk use for a retention policy.
package settings

import (
	"context"
	"fmt"
	"sync"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/store"
)

// Values are the owner-tunable runtime settings.
type Values struct {
	RetentionRawHours        int `json:"retention_raw_hours"`
	RetentionMinuteDays      int `json:"retention_minute_days"`
	RetentionHourDays        int `json:"retention_hour_days"`
	DiskQuotaMB              int `json:"disk_quota_mb"`
	DefaultSampleIntervalSec int `json:"default_sample_interval_sec"`
}

// Retention converts to the store's retention policy.
func (v Values) Retention() store.Retention {
	return store.Retention{RawHours: v.RetentionRawHours, MinuteDays: v.RetentionMinuteDays, HourDays: v.RetentionHourDays}
}

// QuotaBytes is the disk quota in bytes.
func (v Values) QuotaBytes() int64 { return int64(v.DiskQuotaMB) << 20 }

// Patch is a partial update; nil fields are unchanged.
type Patch struct {
	RetentionRawHours        *int `json:"retention_raw_hours"`
	RetentionMinuteDays      *int `json:"retention_minute_days"`
	RetentionHourDays        *int `json:"retention_hour_days"`
	DiskQuotaMB              *int `json:"disk_quota_mb"`
	DefaultSampleIntervalSec *int `json:"default_sample_interval_sec"`
}

// Apply returns v with the patch applied.
func (p Patch) Apply(v Values) Values {
	set := func(dst *int, src *int) {
		if src != nil {
			*dst = *src
		}
	}
	set(&v.RetentionRawHours, p.RetentionRawHours)
	set(&v.RetentionMinuteDays, p.RetentionMinuteDays)
	set(&v.RetentionHourDays, p.RetentionHourDays)
	set(&v.DiskQuotaMB, p.DiskQuotaMB)
	set(&v.DefaultSampleIntervalSec, p.DefaultSampleIntervalSec)
	return v
}

// Validate returns field errors for out-of-range or inconsistent values.
func Validate(v Values) []api.FieldError {
	var errs []api.FieldError
	rng := func(field string, val, lo, hi int) {
		if val < lo || val > hi {
			errs = append(errs, api.FieldError{Field: field, Message: fmt.Sprintf("must be between %d and %d", lo, hi)})
		}
	}
	rng("retention_raw_hours", v.RetentionRawHours, 1, 168)
	rng("retention_minute_days", v.RetentionMinuteDays, 1, 90)
	rng("retention_hour_days", v.RetentionHourDays, 1, 3650)
	rng("disk_quota_mb", v.DiskQuotaMB, 16, 1<<20)
	rng("default_sample_interval_sec", v.DefaultSampleIntervalSec, 1, 60)
	if v.RetentionMinuteDays*24 < v.RetentionRawHours {
		errs = append(errs, api.FieldError{Field: "retention_minute_days", Message: "must cover at least the raw retention"})
	}
	if v.RetentionHourDays < v.RetentionMinuteDays {
		errs = append(errs, api.FieldError{Field: "retention_hour_days", Message: "must be at least the minute retention"})
	}
	return errs
}

// Service caches the effective settings.
type Service struct {
	st       *store.Store
	defaults Values
	mu       sync.RWMutex
	cur      Values
}

// New creates a service with environment defaults.
func New(st *store.Store, defaults Values) *Service {
	return &Service{st: st, defaults: defaults, cur: defaults}
}

// Load reads stored overrides on top of the defaults.
func (s *Service) Load(ctx context.Context) error {
	stored, err := s.st.IntSettings(ctx)
	if err != nil {
		return err
	}
	v := s.defaults
	pick := func(dst *int, key string) {
		if n, ok := stored[key]; ok {
			*dst = n
		}
	}
	pick(&v.RetentionRawHours, store.SettingRetentionRawHours)
	pick(&v.RetentionMinuteDays, store.SettingRetentionMinuteDays)
	pick(&v.RetentionHourDays, store.SettingRetentionHourDays)
	pick(&v.DiskQuotaMB, store.SettingDiskQuotaMB)
	pick(&v.DefaultSampleIntervalSec, store.SettingDefaultInterval)
	if errs := Validate(v); len(errs) > 0 {
		v = s.defaults
	}
	s.mu.Lock()
	s.cur = v
	s.mu.Unlock()
	return nil
}

// Get returns the effective settings.
func (s *Service) Get() Values {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cur
}

// ValidationError carries field errors from Update.
type ValidationError struct{ Fields []api.FieldError }

func (e *ValidationError) Error() string { return "settings: invalid values" }

// Update validates and persists a patch.
func (s *Service) Update(ctx context.Context, p Patch) (Values, error) {
	next := p.Apply(s.Get())
	if errs := Validate(next); len(errs) > 0 {
		return Values{}, &ValidationError{Fields: errs}
	}
	if err := s.st.PutIntSettings(ctx, map[string]int{
		store.SettingRetentionRawHours:   next.RetentionRawHours,
		store.SettingRetentionMinuteDays: next.RetentionMinuteDays,
		store.SettingRetentionHourDays:   next.RetentionHourDays,
		store.SettingDiskQuotaMB:         next.DiskQuotaMB,
		store.SettingDefaultInterval:     next.DefaultSampleIntervalSec,
	}); err != nil {
		return Values{}, err
	}
	s.mu.Lock()
	s.cur = next
	s.mu.Unlock()
	return next, nil
}
