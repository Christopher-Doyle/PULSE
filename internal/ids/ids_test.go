package ids

import (
	"strings"
	"testing"
)

func TestNewUUIDIsVersion4AndUnique(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		u := NewUUID()
		if !IsUUID(u) {
			t.Fatalf("%q is not a canonical UUID", u)
		}
		if u[14] != '4' || !strings.ContainsRune("89ab", rune(u[19])) {
			t.Fatalf("%q is not version 4 / RFC variant", u)
		}
		if seen[u] {
			t.Fatalf("duplicate UUID %s", u)
		}
		seen[u] = true
	}
}

func TestIsUUIDRejectsNonCanonical(t *testing.T) {
	for _, s := range []string{"", "not-a-uuid", "7D3F0A52-1C4E-4B8A-9F2D-6E5B4A3C2D10", "7d3f0a52-1c4e-4b8a-9f2d-6e5b4a3c2d1", "../../etc/passwd"} {
		if IsUUID(s) {
			t.Errorf("IsUUID(%q) = true", s)
		}
	}
}

func TestTokensAreWellFormedAndHashed(t *testing.T) {
	tok := NewToken(AgentTokenPrefix)
	if !WellFormedToken(tok, AgentTokenPrefix) {
		t.Fatalf("token %q not well formed", tok)
	}
	if WellFormedToken(tok, RegistrationTokenPrefix) {
		t.Fatal("agent token accepted as registration token")
	}
	if WellFormedToken(AgentTokenPrefix+"short", AgentTokenPrefix) {
		t.Fatal("short token accepted")
	}
	h := HashToken(tok)
	if len(h) != 64 || strings.Contains(h, tok) {
		t.Fatalf("bad hash %q", h)
	}
	if !EqualHash(h, HashToken(tok)) || EqualHash(h, HashToken(NewToken(AgentTokenPrefix))) {
		t.Fatal("hash comparison wrong")
	}
}

func TestRedactNeverReturnsSecret(t *testing.T) {
	tok := NewToken(AgentTokenPrefix)
	r := Redact(tok)
	if strings.Contains(r, tok[12:]) {
		t.Fatalf("redacted value leaks secret: %s", r)
	}
	if Redact("abc") != "[redacted]" {
		t.Fatal("short secrets must be fully redacted")
	}
}
