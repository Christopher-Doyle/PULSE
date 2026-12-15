// Package config loads server settings from the environment and an optional
// .env file, applying the defaults documented in .env.example.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Environments.
const (
	EnvDevelopment = "development"
	EnvDemo        = "demo"
	EnvTest        = "test"
	EnvProduction  = "production"
)

// Config is the validated server configuration.
type Config struct {
	Env          string
	Host         string
	Port         int
	AllowedHosts []string
	TLSCert      string
	TLSKey       string
	LogLevel     slog.Level
	DataDir      string
	DatabasePath string
	DemoMode     bool

	RetentionRawHours   int
	RetentionMinuteDays int
	RetentionHourDays   int
	DiskQuotaMB         int
}

// Addr is the listen address.
func (c Config) Addr() string { return net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) }

// TLSEnabled reports whether a certificate and key are configured.
func (c Config) TLSEnabled() bool { return c.TLSCert != "" && c.TLSKey != "" }

// Lookup reads a setting; os.LookupEnv in production, a map in tests.
type Lookup func(key string) (string, bool)

// Load reads configuration. Environment variables win over values from the
// .env file at dotenvPath (ignored if it does not exist).
func Load(dotenvPath string, demo bool) (Config, error) {
	file := map[string]string{}
	if dotenvPath != "" {
		f, err := os.Open(dotenvPath)
		if err == nil {
			file, err = ParseDotenv(f)
			f.Close()
			if err != nil {
				return Config{}, fmt.Errorf("config: %s: %w", dotenvPath, err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return Config{}, err
		}
	}
	lookup := func(k string) (string, bool) {
		if v, ok := os.LookupEnv(k); ok {
			return v, true
		}
		v, ok := file[k]
		return v, ok
	}
	return FromLookup(lookup, demo)
}

// FromLookup builds and validates a Config. demo forces demo mode (the
// `pulse-server demo` command).
func FromLookup(get Lookup, demo bool) (Config, error) {
	str := func(k, def string) string {
		if v, ok := get(k); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		return def
	}
	var errs []error
	num := func(k string, def, lo, hi int) int {
		raw := str(k, "")
		if raw == "" {
			return def
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < lo || n > hi {
			errs = append(errs, fmt.Errorf("%s must be an integer between %d and %d", k, lo, hi))
			return def
		}
		return n
	}
	boolean := func(k string, def bool) bool {
		raw := str(k, "")
		if raw == "" {
			return def
		}
		b, err := strconv.ParseBool(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s must be true or false", k))
			return def
		}
		return b
	}

	c := Config{
		Env:                 str("APP_ENV", EnvDevelopment),
		Host:                str("APP_HOST", "127.0.0.1"),
		Port:                num("APP_PORT", 4320, 1, 65535),
		TLSCert:             str("APP_TLS_CERT", ""),
		TLSKey:              str("APP_TLS_KEY", ""),
		DataDir:             str("DATA_DIR", ""),
		DemoMode:            boolean("DEMO_MODE", false) || demo,
		RetentionRawHours:   num("RETENTION_RAW_HOURS", 24, 1, 24*7),
		RetentionMinuteDays: num("RETENTION_MINUTE_DAYS", 7, 1, 90),
		RetentionHourDays:   num("RETENTION_DAYS", 30, 1, 3650),
		DiskQuotaMB:         num("DISK_QUOTA_MB", 1024, 16, 1<<20),
	}
	if demo {
		c.Env = EnvDemo
	}
	switch c.Env {
	case EnvDevelopment, EnvDemo, EnvTest, EnvProduction:
	default:
		errs = append(errs, fmt.Errorf("APP_ENV must be one of development, demo, test, production"))
	}
	for _, h := range strings.Split(str("APP_ALLOWED_HOSTS", ""), ",") {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			c.AllowedHosts = append(c.AllowedHosts, h)
		}
	}
	if err := c.LogLevel.UnmarshalText([]byte(str("LOG_LEVEL", "info"))); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL must be debug, info, warn or error"))
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		errs = append(errs, errors.New("APP_TLS_CERT and APP_TLS_KEY must be set together"))
	}
	if !IsLoopbackHost(c.Host) && !c.TLSEnabled() {
		errs = append(errs, fmt.Errorf("APP_HOST=%s is not a loopback address; refusing to listen without APP_TLS_CERT and APP_TLS_KEY", c.Host))
	}
	if c.RetentionMinuteDays*24 < c.RetentionRawHours {
		errs = append(errs, errors.New("RETENTION_MINUTE_DAYS must cover at least RETENTION_RAW_HOURS"))
	}
	if c.RetentionHourDays < c.RetentionMinuteDays {
		errs = append(errs, errors.New("RETENTION_DAYS must be at least RETENTION_MINUTE_DAYS"))
	}
	if c.DataDir == "" {
		c.DataDir = DefaultDataDir()
	}
	c.DatabasePath = databasePath(str("DATABASE_URL", ""), c.DataDir, c.DemoMode)
	return c, errors.Join(errs...)
}

func databasePath(raw, dataDir string, demo bool) string {
	if raw == "" {
		name := "pulse.db"
		if demo {
			name = "pulse-demo.db"
		}
		return filepath.Join(dataDir, name)
	}
	raw = strings.TrimPrefix(raw, "sqlite://")
	raw = strings.TrimPrefix(raw, "file:")
	if i := strings.IndexByte(raw, '?'); i >= 0 {
		raw = raw[:i]
	}
	return filepath.Clean(raw)
}

// DefaultDataDir is %LOCALAPPDATA%\pulse-data on Windows and
// $XDG_DATA_HOME/pulse (or ~/.local/share/pulse) elsewhere.
func DefaultDataDir() string {
	if runtime.GOOS == "windows" {
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, "pulse-data")
		}
	}
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "pulse")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "pulse-data"
	}
	return filepath.Join(home, ".local", "share", "pulse")
}

// IsLoopbackHost reports whether host is localhost or a loopback IP.
func IsLoopbackHost(host string) bool {
	h := strings.Trim(strings.ToLower(host), "[]")
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// ParseDotenv reads KEY=VALUE lines. Blank lines and # comments are skipped;
// values may be wrapped in single or double quotes. No variable expansion.
func ParseDotenv(r io.Reader) (map[string]string, error) {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	line := 0
	for sc.Scan() {
		line++
		s := strings.TrimSpace(sc.Text())
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		s = strings.TrimPrefix(s, "export ")
		k, v, ok := strings.Cut(s, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return nil, fmt.Errorf("line %d: expected KEY=VALUE", line)
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		out[k] = v
	}
	return out, sc.Err()
}
