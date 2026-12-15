// Package agent runs the PULSE agent: it registers with a server, samples
// the host on a fixed cadence, buffers samples through outages and delivers
// them in bounded batches.
package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Credentials are what registration returns, kept in the user's config
// directory. The agent token is a secret: it is never logged or printed.
type Credentials struct {
	Server       string    `json:"server"`
	DeviceID     string    `json:"device_id"`
	AgentToken   string    `json:"agent_token"`
	Label        string    `json:"label"`
	RegisteredAt time.Time `json:"registered_at"`
}

// LogValue keeps the token out of logs.
func (c Credentials) LogValue() slog.Value {
	return slog.GroupValue(slog.String("server", c.Server), slog.String("device_id", c.DeviceID),
		slog.String("label", c.Label), slog.String("agent_token", "[redacted]"))
}

// ConfigEnv overrides the credentials file location.
const ConfigEnv = "PULSE_AGENT_CONFIG"

// DefaultPath is <user config dir>/pulse/agent.json, for example
// %AppData%\pulse\agent.json on Windows or ~/.config/pulse/agent.json on
// Linux, unless PULSE_AGENT_CONFIG names another file.
func DefaultPath() (string, error) {
	if p := os.Getenv(ConfigEnv); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("finding the user config directory: %w", err)
	}
	return filepath.Join(dir, "pulse", "agent.json"), nil
}

// SaveCredentials writes the file atomically, readable by its owner only
// (0600 in a 0700 directory on Unix; Windows user profile folders are
// already private to the account).
func SaveCredentials(path string, c Credentials) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".agent-*.json")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // no-op after a successful rename
	if err := f.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		f.Close()
		return err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ErrNotRegistered means there is no credentials file yet.
var ErrNotRegistered = errors.New("this agent is not registered yet; run: pulse-agent register --server <url> --token <registration token>")

// LoadCredentials reads the file. On Unix it refuses a file that other
// users can read, because the token would be exposed.
func LoadCredentials(path string) (Credentials, error) {
	st, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Credentials{}, ErrNotRegistered
	}
	if err != nil {
		return Credentials{}, err
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		return Credentials{}, fmt.Errorf("%s is readable by other users (mode %v); run: chmod 600 %s", path, st.Mode().Perm(), path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Credentials{}, err
	}
	var c Credentials
	if err := json.Unmarshal(data, &c); err != nil {
		return Credentials{}, fmt.Errorf("%s is not a valid credentials file: %w", path, err)
	}
	if c.Server == "" || c.DeviceID == "" || c.AgentToken == "" {
		return Credentials{}, fmt.Errorf("%s is incomplete; register again", path)
	}
	return c, nil
}
