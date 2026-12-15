package auth

import (
	"strings"
	"testing"
)

func TestHashAndVerify(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("unexpected encoding %s", h)
	}
	if ok, err := VerifyPassword("correct horse battery", h); !ok || err != nil {
		t.Fatalf("verify correct = %v, %v", ok, err)
	}
	if ok, _ := VerifyPassword("correct horse batterY", h); ok {
		t.Fatal("wrong password verified")
	}
	h2, _ := HashPassword("correct horse battery")
	if h == h2 {
		t.Fatal("salts must differ")
	}
}

func TestVerifyRejectsMalformedOrHostileHashes(t *testing.T) {
	for _, h := range []string{
		"", "plaintext", "$argon2i$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=18$m=19456,t=2,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=99999999,t=2,p=1$c2FsdA$aGFzaA", // memory bomb
		"$argon2id$v=19$m=19456,t=2,p=1$!!$aGFzaA",
	} {
		if ok, err := VerifyPassword("x", h); ok || err == nil {
			t.Errorf("hash %q: ok=%v err=%v", h, ok, err)
		}
	}
}

func TestValidateUsername(t *testing.T) {
	for u, ok := range map[string]bool{
		"owner": true, "chris.d-1_x": true, "": false, "Owner": false,
		strings.Repeat("a", 33): false, "ownеr": false, // Cyrillic е
		"own er": false, "admin\u0000": false,
	} {
		if got := ValidateUsername(u) == ""; got != ok {
			t.Errorf("ValidateUsername(%q) ok=%v want %v", u, got, ok)
		}
	}
}

func TestValidatePassword(t *testing.T) {
	for p, ok := range map[string]bool{
		"short":                    false,
		"twelve chars":             true,
		strings.Repeat("x", 128):   true,
		strings.Repeat("x", 129):   false,
		strings.Repeat(" ", 20):    false,
		"pässwörd-ünïcode":         true,
		strings.Repeat("€", 128):   true, // 384 bytes
		string([]byte{0xff, 0xfe}): false,
	} {
		if got := ValidatePassword(p) == ""; got != ok {
			t.Errorf("ValidatePassword(%q) ok=%v want %v", p, got, ok)
		}
	}
}
