package redact

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// FuzzMasker checks that no known value of four or more runes survives
// masking, whatever the surrounding text.
func FuzzMasker(f *testing.F) {
	f.Add("synthetic-1", "abcd", "[3/4] RUN echo synthetic-1 abcd")
	f.Add("x***", "abcd", "xabcd")
	f.Add("****", "*****", "*********")
	f.Add("abcdef", "cdefgh", "abcdefgh")
	f.Fuzz(func(t *testing.T, v1, v2, s string) {
		m := NewMasker([]string{v1, v2})
		got := m.String(s)
		for _, v := range []string{v1, v2} {
			if utf8.RuneCountInString(v) >= 4 && strings.Contains(got, v) {
				t.Fatalf("String(%q) with values %q, %q = %q still contains %q", s, v1, v2, got, v)
			}
		}
	})
}
