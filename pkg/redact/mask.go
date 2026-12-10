package redact

import (
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// Mask replaces a masked known value or credential. It appears only on
// stderr with --redact on and in credential masking.
const Mask = "***"

// Elided replaces a value in an instruction display. It is always applied.
const Elided = "…"

// minValueRunes is the shortest value a Masker masks; shorter values would
// mask ordinary words and numbers.
const minValueRunes = 4

// Masker masks known values, longest first, in free text. A nil Masker masks
// credentials only.
type Masker struct {
	r *strings.Replacer // nil when there are no values
}

// NewMasker returns a Masker for values. Values shorter than four runes and
// duplicates are dropped.
func NewMasker(values []string) *Masker {
	seen := make(map[string]bool, len(values))
	var vs []string
	for _, v := range values {
		if utf8.RuneCountInString(v) < minValueRunes || seen[v] {
			continue
		}
		seen[v] = true
		vs = append(vs, v)
	}
	if len(vs) == 0 {
		return &Masker{}
	}
	sort.Slice(vs, func(i, j int) bool {
		if len(vs[i]) != len(vs[j]) {
			return len(vs[i]) > len(vs[j])
		}
		return vs[i] < vs[j]
	})
	pairs := make([]string, 0, 2*len(vs))
	for _, v := range vs {
		pairs = append(pairs, v, Mask)
	}
	return &Masker{r: strings.NewReplacer(pairs...)}
}

// String masks every known value in s with [Mask] and then applies
// [Credentials]. Values that only appear once others are masked are masked
// too.
func (m *Masker) String(s string) string {
	s = m.values(s)
	s = Credentials(s)
	return m.values(s)
}

// values replaces known values until none is left. Each replacement shortens
// s, because values are longer than Mask, so the loop ends.
func (m *Masker) values(s string) string {
	if m == nil || m.r == nil {
		return s
	}
	for {
		next := m.r.Replace(s)
		if next == s {
			return s
		}
		s = next
	}
}

// credentialRule masks the text a pattern matches; repl may keep groups.
type credentialRule struct {
	re   *regexp.Regexp
	repl string
}

// credentialRules are applied in order. URL rules come first, so that query
// strings are masked as a whole. Every rule is idempotent.
var credentialRules = []credentialRule{
	// URL userinfo: scheme://user:pass@host → scheme://***@host.
	{regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^\s/@?#]+@`), "${1}" + Mask + "@"},
	// URL query strings: ...?a=b → ...?***.
	{regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://[^\s?#]*)\?[^\s#]*`), "${1}?" + Mask},
	// PEM private keys, also when the END line is missing.
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----(?:.*?-----END [A-Z0-9 ]*PRIVATE KEY-----|.*)`), Mask},
	// Bearer tokens.
	{regexp.MustCompile(`(?i)\b(bearer\s+)\S+`), "${1}" + Mask},
	// AWS access key ids.
	{regexp.MustCompile(`AKIA[0-9A-Z]{16}`), Mask},
	// GitHub tokens.
	{regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{20,}`), Mask},
	// GitLab personal access tokens.
	{regexp.MustCompile(`glpat-[A-Za-z0-9_-]{20,}`), Mask},
	// JWT-like strings.
	{regexp.MustCompile(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`), Mask},
	// Assignments to secret-looking names, including the secret keys of
	// cache backends (secret_access_key, account_key); the name is kept.
	{regexp.MustCompile(`(?i)([a-z0-9_.-]*(?:password|passwd|secret|token|api[_-]?key|secret[_-]?(?:access[_-]?)?key|account[_-]?key)\s*[=:]\s*)\S+`), "${1}" + Mask},
}

// Credentials masks credentials in s with [Mask]: URL userinfo and query
// strings, Bearer tokens, AWS access key ids, GitHub and GitLab tokens,
// JWT-like strings, PEM private keys and password, secret, token, API key
// and secret key assignments (design §8). It is always applied, whatever
// --redact says.
func Credentials(s string) string {
	for _, r := range credentialRules {
		s = r.re.ReplaceAllString(s, r.repl)
	}
	return s
}
