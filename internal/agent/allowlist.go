package agent

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/health"
)

// AllowlistEnv overrides the allowlist file location.
const AllowlistEnv = "PULSE_AGENT_ALLOWLIST"

// AllowlistPath is allowlist.txt next to the credentials file, unless
// PULSE_AGENT_ALLOWLIST names another file.
func AllowlistPath(credentialsPath string) string {
	if p := os.Getenv(AllowlistEnv); p != "" {
		return p
	}
	return filepath.Join(filepath.Dir(credentialsPath), "allowlist.txt")
}

// Allowlist is the agent's local list of URLs it may probe. The server
// chooses which targets to ask for; only those also listed here are
// probed, so a misconfigured or compromised server cannot point the agent
// at other addresses. The file is re-read when it changes.
//
// Format: one URL per line; blank lines and lines starting with # are
// ignored. URLs are compared in normalised form (lower-case scheme and
// host, default ports dropped). A line of the form "local <url>" also lets
// that URL resolve to a loopback or private address; the server must allow
// it too, so neither side alone can point the agent at the local network.
type Allowlist struct {
	path string

	mu      sync.Mutex
	urls    map[string]bool // normalised URL → may resolve to a local address
	modTime time.Time
	size    int64
	loaded  bool
}

// NewAllowlist returns an allowlist backed by path. A missing file means
// nothing may be probed.
func NewAllowlist(path string) *Allowlist { return &Allowlist{path: path, urls: map[string]bool{}} }

// Path returns the file location.
func (a *Allowlist) Path() string { return a.path }

// Refresh re-reads the file if it changed and returns problems with
// individual lines (those lines are skipped).
func (a *Allowlist) Refresh() (problems []string, err error) {
	st, err := os.Stat(a.path)
	a.mu.Lock()
	defer a.mu.Unlock()
	if errors.Is(err, fs.ErrNotExist) {
		a.urls, a.loaded = map[string]bool{}, true
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if a.loaded && st.ModTime().Equal(a.modTime) && st.Size() == a.size {
		return nil, nil
	}
	data, err := os.ReadFile(a.path)
	if err != nil {
		return nil, err
	}
	urls := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for line := 1; sc.Scan(); line++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		local := false
		if rest, ok := strings.CutPrefix(text, "local "); ok {
			local, text = true, strings.TrimSpace(rest)
		}
		n, err := health.Normalize(text)
		if err != nil {
			problems = append(problems, fmt.Sprintf("line %d: %s %s", line, text, err))
			continue
		}
		urls[n] = urls[n] || local
	}
	a.urls, a.modTime, a.size, a.loaded = urls, st.ModTime(), st.Size(), true
	return problems, sc.Err()
}

// Allowed reports whether a normalised URL is listed.
func (a *Allowlist) Allowed(normalized string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, ok := a.urls[normalized]
	return ok
}

// AllowsLocal reports whether a URL is listed with the local marker.
func (a *Allowlist) AllowsLocal(raw string) bool {
	n, err := health.Normalize(raw)
	if err != nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.urls[n]
}

// Len returns the number of listed URLs.
func (a *Allowlist) Len() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.urls)
}
