package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func lookup(m map[string]string) Lookup {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestDefaultsBindLoopback(t *testing.T) {
	c, err := FromLookup(lookup(map[string]string{"DATA_DIR": "/data"}), false)
	if err != nil {
		t.Fatal(err)
	}
	if c.Addr() != "127.0.0.1:4320" {
		t.Errorf("Addr = %s, want 127.0.0.1:4320", c.Addr())
	}
	if c.Env != EnvDevelopment || c.DemoMode {
		t.Errorf("env=%s demo=%v", c.Env, c.DemoMode)
	}
	if c.RetentionRawHours != 24 || c.RetentionMinuteDays != 7 || c.RetentionHourDays != 30 {
		t.Errorf("retention defaults = %d/%d/%d", c.RetentionRawHours, c.RetentionMinuteDays, c.RetentionHourDays)
	}
	if c.DatabasePath != filepath.Join("/data", "pulse.db") {
		t.Errorf("DatabasePath = %s", c.DatabasePath)
	}
}

func TestDemoUsesSeparateDatabase(t *testing.T) {
	c, err := FromLookup(lookup(map[string]string{"DATA_DIR": "/data"}), true)
	if err != nil {
		t.Fatal(err)
	}
	if !c.DemoMode || c.Env != EnvDemo || filepath.Base(c.DatabasePath) != "pulse-demo.db" {
		t.Fatalf("demo config = %+v", c)
	}
}

func TestNonLoopbackRequiresTLS(t *testing.T) {
	_, err := FromLookup(lookup(map[string]string{"APP_HOST": "0.0.0.0"}), false)
	if err == nil || !strings.Contains(err.Error(), "refusing to listen") {
		t.Fatalf("err = %v, want refusal for 0.0.0.0 without TLS", err)
	}
	_, err = FromLookup(lookup(map[string]string{
		"APP_HOST": "192.168.1.10", "APP_TLS_CERT": "c.pem", "APP_TLS_KEY": "k.pem",
	}), false)
	if err != nil {
		t.Fatalf("TLS-enabled LAN bind rejected: %v", err)
	}
}

func TestInvalidValuesAreReported(t *testing.T) {
	_, err := FromLookup(lookup(map[string]string{
		"APP_PORT": "99999", "APP_ENV": "staging", "LOG_LEVEL": "loud", "APP_TLS_CERT": "only-cert",
	}), false)
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{"APP_PORT", "APP_ENV", "LOG_LEVEL", "set together"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %s", err, want)
		}
	}
}

func TestRetentionOrderingEnforced(t *testing.T) {
	_, err := FromLookup(lookup(map[string]string{"RETENTION_MINUTE_DAYS": "10", "RETENTION_DAYS": "5"}), false)
	if err == nil {
		t.Fatal("hour retention shorter than minute retention must be rejected")
	}
}

func TestDatabaseURLForms(t *testing.T) {
	for in, want := range map[string]string{
		"/var/pulse/x.db":          "/var/pulse/x.db",
		"file:/var/pulse/x.db?a=b": "/var/pulse/x.db",
		"sqlite:///var/pulse/x.db": "/var/pulse/x.db",
	} {
		if got := databasePath(in, "/d", false); filepath.ToSlash(got) != want {
			t.Errorf("databasePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsLoopbackHost(t *testing.T) {
	for h, want := range map[string]bool{
		"127.0.0.1": true, "localhost": true, "::1": true, "[::1]": true, "127.0.0.2": true,
		"0.0.0.0": false, "192.168.0.1": false, "example.com": false, "": false,
	} {
		if got := IsLoopbackHost(h); got != want {
			t.Errorf("IsLoopbackHost(%q) = %v", h, got)
		}
	}
}

func TestParseDotenv(t *testing.T) {
	m, err := ParseDotenv(strings.NewReader("# c\nA=1\nexport B = \"two words\"\nC='x=y'\n\n"))
	if err != nil {
		t.Fatal(err)
	}
	if m["A"] != "1" || m["B"] != "two words" || m["C"] != "x=y" {
		t.Fatalf("parsed %v", m)
	}
	if _, err := ParseDotenv(strings.NewReader("novalue\n")); err == nil {
		t.Fatal("expected error for line without =")
	}
}
