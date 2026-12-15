package settings

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/Christopher-Doyle/PULSE/internal/store"
	"github.com/Christopher-Doyle/PULSE/internal/testutil"
)

var defaults = Values{RetentionRawHours: 24, RetentionMinuteDays: 7, RetentionHourDays: 30, DiskQuotaMB: 1024, DefaultSampleIntervalSec: 5}

func newService(t *testing.T) *Service {
	t.Helper()
	st, err := store.Open(filepath.Join(testutil.TempDir(t), "p.db"), store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return New(st, defaults)
}

func TestValidateRejectsInconsistentRetention(t *testing.T) {
	bad := defaults
	bad.RetentionMinuteDays = 40
	bad.RetentionHourDays = 30
	if errs := Validate(bad); len(errs) != 1 || errs[0].Field != "retention_hour_days" {
		t.Fatalf("errs = %+v", errs)
	}
	if errs := Validate(defaults); len(errs) != 0 {
		t.Fatalf("defaults invalid: %+v", errs)
	}
	zero := Values{}
	if errs := Validate(zero); len(errs) < 5 {
		t.Fatalf("zero values should fail every range check, got %+v", errs)
	}
}

func TestUpdatePersistsAndReloads(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	h := 12
	if _, err := s.Update(ctx, Patch{RetentionRawHours: &h}); err != nil {
		t.Fatal(err)
	}
	fresh := New(s.st, defaults)
	if err := fresh.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if got := fresh.Get().RetentionRawHours; got != 12 {
		t.Fatalf("reloaded raw hours = %d, want 12", got)
	}
}

func TestUpdateRejectsInvalidPatch(t *testing.T) {
	s := newService(t)
	bad := 0
	_, err := s.Update(context.Background(), Patch{DiskQuotaMB: &bad})
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Fields[0].Field != "disk_quota_mb" {
		t.Fatalf("err = %v", err)
	}
	if s.Get().DiskQuotaMB != 1024 {
		t.Fatal("invalid patch must not change settings")
	}
}

func TestProjectionScalesWithRetentionAndDevices(t *testing.T) {
	one := ProjectBytes(ProjectionInput{SampleIntervalsSec: []int{5}}, defaults)
	two := ProjectBytes(ProjectionInput{SampleIntervalsSec: []int{5, 5}}, defaults)
	if one <= 0 || two != 2*one {
		t.Fatalf("one=%d two=%d", one, two)
	}
	shorter := defaults
	shorter.RetentionRawHours = 12
	if ProjectBytes(ProjectionInput{SampleIntervalsSec: []int{5}}, shorter) >= one {
		t.Fatal("shorter raw retention must project less disk")
	}
	// 5 s cadence, 24 h raw: 720/h * 24 * 7 metrics * 110 B ≈ 13.3 MB of raw data.
	raw := int64(720 * 24 * MetricsPerDevice * BytesPerRawSample)
	if one < raw {
		t.Fatalf("projection %d below raw component %d", one, raw)
	}
}

func TestProjectionRatesMatchDirectFormula(t *testing.T) {
	in := ProjectionInput{SampleIntervalsSec: []int{5, 10, 0}, Checks: 3}
	r := ProjectionRates(in)
	// Device at 5 s: 720 samples/h; at 10 s: 360; the 0 s entry is ignored.
	wantRaw := int64(720+360) * MetricsPerDevice * BytesPerRawSample
	if r.PerRawHour != wantRaw {
		t.Fatalf("per raw hour = %d, want %d", r.PerRawHour, wantRaw)
	}
	// Three checks, each every 30 s whatever the sample interval: 2,880 a day.
	wantMinute := 2*int64(1440*MetricsPerDevice*BytesPerRollupRow) + 3*2880*BytesPerHealthCheck
	if r.PerMinuteDay != wantMinute {
		t.Fatalf("per minute day = %d, want %d", r.PerMinuteDay, wantMinute)
	}
	v := defaults
	got := r.Bytes(v)
	want := wantRaw*int64(v.RetentionRawHours) + wantMinute*int64(v.RetentionMinuteDays) + r.PerHourDay*int64(v.RetentionHourDays)
	if got != want || got != ProjectBytes(in, v) {
		t.Fatalf("bytes = %d, want %d", got, want)
	}
}
