package api

import "testing"

func TestPrintable(t *testing.T) {
	cases := []struct {
		s    string
		max  int
		want bool
	}{
		{"web server", 64, true},
		{"Café ☕ 東京", 64, true},
		{"", 64, true},
		{"0123456789", 10, true},
		{"01234567890", 10, false},
		{"tab\there", 64, false},
		{"bell\a", 64, false},
		{"evil\u202Egnp.exe", 64, false}, // right-to-left override
		{"zero\u200Bwidth", 64, false},
		{"isolate\u2066x\u2069", 64, false},
		{"bad \xff utf8", 64, false},
	}
	for _, c := range cases {
		if got := Printable(c.s, c.max); got != c.want {
			t.Errorf("Printable(%q, %d) = %v, want %v", c.s, c.max, got, c.want)
		}
	}
}
