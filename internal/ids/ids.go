// Package ids generates random identifiers and secret tokens and hashes
// tokens for storage. Only hashes of secrets are ever persisted.
package ids

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

// Token prefixes make leaked secrets recognisable and let logs redact them.
const (
	AgentTokenPrefix        = "pulse_at_"
	RegistrationTokenPrefix = "pulse_rt_"
	SessionPrefix           = "pulse_s_"
)

var uuidRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// NewUUID returns a random RFC 9562 version 4 UUID in lower case.
func NewUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("ids: crypto/rand failed: %v", err))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// IsUUID reports whether s is a canonical lower-case UUID.
func IsUUID(s string) bool { return uuidRE.MatchString(s) }

// NewToken returns prefix + 256 random bits, base64url encoded.
func NewToken(prefix string) string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("ids: crypto/rand failed: %v", err))
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b[:])
}

// HashToken returns the hex SHA-256 of a token. Tokens carry 256 bits of
// entropy, so a fast hash is sufficient (no password stretching needed).
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// EqualHash compares two hashes in constant time.
func EqualHash(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// WellFormedToken reports whether s looks like a token with the prefix,
// without revealing anything about stored tokens.
func WellFormedToken(s, prefix string) bool {
	if !strings.HasPrefix(s, prefix) || len(s) != len(prefix)+43 {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(s[len(prefix):])
	return err == nil
}

// Redact hides all but a short prefix of a secret for logs.
func Redact(s string) string {
	if len(s) <= 12 {
		return "[redacted]"
	}
	return s[:12] + "…[redacted]"
}
