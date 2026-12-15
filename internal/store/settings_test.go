package store

import (
	"context"
	"testing"
)

func TestIntSettingsRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	got, err := s.IntSettings(ctx)
	if err != nil || len(got) != 0 {
		t.Fatalf("fresh settings = %v, %v", got, err)
	}
	if err := s.PutIntSettings(ctx, map[string]int{SettingRetentionRawHours: 12, SettingDiskQuotaMB: 256}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutIntSettings(ctx, map[string]int{SettingRetentionRawHours: 6}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.IntSettings(ctx)
	if got[SettingRetentionRawHours] != 6 || got[SettingDiskQuotaMB] != 256 {
		t.Fatalf("settings = %v", got)
	}
}

func TestAuditAppends(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, nil)
	if err := s.Audit(ctx, AuditEvent{Actor: "owner", Action: "device.delete", ResourceID: "x", CorrelationID: "c1", Detail: map[string]any{"label": "alpha"}}); err != nil {
		t.Fatal(err)
	}
	var n int
	var detail string
	if err := s.r.QueryRowContext(ctx, `SELECT count(*), max(detail_json) FROM audit_event`).Scan(&n, &detail); err != nil || n != 1 || detail != `{"label":"alpha"}` {
		t.Fatalf("audit rows=%d detail=%s err=%v", n, detail, err)
	}
}
