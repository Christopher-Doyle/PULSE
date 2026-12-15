// Package auth implements the single-owner dashboard authentication:
// Argon2id password hashing, database-backed sessions, CSRF tokens and
// login rate limiting (ADR 0002).
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Argon2id parameters (OWASP minimum: 19 MiB, 2 iterations, 1 lane).
const (
	argonTime    = 2
	argonMemory  = 19 * 1024
	argonThreads = 1
	argonKeyLen  = 32
	saltLen      = 16
)

// Password bounds. The upper bound limits hashing cost per request.
const (
	MinPasswordRunes = 12
	MaxPasswordRunes = 128
	maxPasswordBytes = 512
)

// Usernames are restricted to a small ASCII alphabet, which sidesteps
// Unicode normalisation and confusable-character attacks entirely.
var usernameRE = regexp.MustCompile(`^[a-z0-9._-]{1,32}$`)

// ValidateUsername returns a message if the username is unacceptable.
func ValidateUsername(u string) string {
	if !usernameRE.MatchString(u) {
		return "must be 1 to 32 characters: lower-case letters, digits, '.', '_' or '-'"
	}
	return ""
}

// ValidatePassword returns a message if the password is unacceptable.
func ValidatePassword(p string) string {
	if !utf8.ValidString(p) {
		return "must be valid UTF-8"
	}
	n := utf8.RuneCountInString(p)
	if n < MinPasswordRunes || n > MaxPasswordRunes || len(p) > maxPasswordBytes {
		return fmt.Sprintf("must be %d to %d characters", MinPasswordRunes, MaxPasswordRunes)
	}
	if strings.TrimSpace(p) == "" {
		return "must not be blank"
	}
	return ""
}

// HashPassword returns an encoded Argon2id hash with a random salt.
func HashPassword(p string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(p), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

var errBadHash = errors.New("auth: malformed password hash")

// VerifyPassword checks p against an encoded hash in constant time. The
// parameters are read from the hash so they can be raised later.
func VerifyPassword(p, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errBadHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errBadHash
	}
	var m, t uint32
	var th uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &th); err != nil || m == 0 || t == 0 || th == 0 || m > 1<<20 || t > 10 {
		return false, errBadHash
	}
	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(parts[4])
	if err != nil {
		return false, errBadHash
	}
	want, err := enc.DecodeString(parts[5])
	if err != nil || len(want) == 0 {
		return false, errBadHash
	}
	got := argon2.IDKey([]byte(p), salt, t, m, th, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
