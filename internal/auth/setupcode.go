package auth

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Christopher-Doyle/PULSE/internal/ids"
)

// SetupCodeFile is the name of the file, in the data directory, that holds
// the one-time code first-run setup asks for.
const SetupCodeFile = "setup-code.txt"

// setupAlphabet avoids letters easily confused when copied by eye (I, L, O, U).
const setupAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// SetupCode guards first-run setup. Before an owner exists, the server
// writes a random code to a file only its own account can read; setup
// succeeds only with that code. Reaching the dashboard is therefore not
// enough to claim it: whoever sets it up must also be able to read the
// server's data directory.
type SetupCode struct{ Path string }

// Ensure writes a new code unless the file already holds one. It reports
// whether it wrote one.
func (c SetupCode) Ensure() (bool, error) {
	if c.Path == "" {
		return false, errors.New("auth: no setup code path")
	}
	if b, err := os.ReadFile(c.Path); err == nil && normaliseCode(string(b)) != "" {
		return false, nil
	}
	return true, c.Renew()
}

// Renew replaces the code with a new one (for example after reset-owner).
func (c SetupCode) Renew() error {
	if c.Path == "" {
		return errors.New("auth: no setup code path")
	}
	raw := make([]byte, 20) // 20 symbols of 5 bits: 100 bits
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	var b strings.Builder
	for i, v := range raw {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(setupAlphabet[int(v)%len(setupAlphabet)])
	}
	text := b.String() + "\n"
	tmp := c.Path + ".tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o600); err != nil {
		return fmt.Errorf("auth: write setup code: %w", err)
	}
	return os.Rename(tmp, c.Path)
}

// Check reports whether given matches the stored code. Case, spaces and
// dashes are ignored. A missing file matches nothing.
func (c SetupCode) Check(given string) bool {
	if c.Path == "" {
		return false
	}
	b, err := os.ReadFile(c.Path)
	if err != nil {
		return false
	}
	want := normaliseCode(string(b))
	got := normaliseCode(given)
	return want != "" && got != "" && ids.EqualHash(got, want)
}

// Remove deletes the code once setup is done.
func (c SetupCode) Remove() error {
	if c.Path == "" {
		return nil
	}
	if err := os.Remove(c.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func normaliseCode(s string) string {
	s = strings.ToUpper(s)
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, s)
}
