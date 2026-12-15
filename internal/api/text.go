package api

import (
	"unicode"
	"unicode/utf8"
)

// Printable reports whether s is valid UTF-8 of at most max characters, all
// of them printable. Control and format characters are refused, which
// includes the bidirectional overrides and zero-width characters that can
// make a name display differently from what it is.
func Printable(s string, max int) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > max {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}
