package redact

import (
	"regexp"
	"strings"
)

// varRef matches a value that is only a variable reference, such as $V,
// ${V} or "$V". It names a variable and carries no value of its own.
var varRef = regexp.MustCompile(`^"?\$(?:[A-Za-z_][A-Za-z0-9_]*|\{[A-Za-z_][A-Za-z0-9_]*\})"?$`)

// Instruction returns original, the text of an instruction of the given kind,
// with every ARG, ENV and LABEL value replaced by [Elided]. Names, layout and
// values that are only a variable reference ($VAR or ${VAR}) are kept.
// Instructions of other kinds are returned unchanged.
func Instruction(kind, original string) string {
	var legacy bool // ENV and LABEL accept "NAME value…"
	switch strings.ToUpper(kind) {
	case "ARG":
	case "ENV", "LABEL":
		legacy = true
	default:
		return original
	}
	toks := tokens(original)
	if len(toks) > 0 && strings.EqualFold(original[toks[0].start:toks[0].end], kind) {
		toks = toks[1:]
	}
	if len(toks) == 0 {
		return original
	}

	type span struct{ start, end int }
	var masked []span
	if legacy && toks[0].eq < 0 {
		if len(toks) > 1 {
			rest := toks[1:]
			s := span{rest[0].start, rest[len(rest)-1].end}
			if len(rest) > 1 || !varRef.MatchString(original[s.start:s.end]) {
				masked = append(masked, s)
			}
		}
	} else {
		for _, t := range toks {
			if t.eq < 0 || t.eq+1 == t.end {
				continue
			}
			if !varRef.MatchString(original[t.eq+1 : t.end]) {
				masked = append(masked, span{t.eq + 1, t.end})
			}
		}
	}

	var b strings.Builder
	last := 0
	for _, s := range masked {
		b.WriteString(original[last:s.start])
		b.WriteString(Elided)
		last = s.end
	}
	b.WriteString(original[last:])
	return b.String()
}

// token is a whitespace-separated word of an instruction. eq is the offset of
// its first unquoted '=', or -1.
type token struct {
	start, end, eq int
}

// tokens splits s into words the way the Dockerfile shell lexer does for
// name=value lists: quotes and backslash escapes keep whitespace inside a
// word, and a backslash before a line break continues the line.
func tokens(s string) []token {
	var (
		out   []token
		cur   = token{start: -1, eq: -1}
		quote byte
	)
	flush := func() {
		if cur.start >= 0 {
			out = append(out, cur)
		}
		cur = token{start: -1, eq: -1}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote == 0 {
			if n := continuation(s, i); n > 0 {
				i += n - 1
				continue
			}
			if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
				flush()
				continue
			}
		}
		if cur.start < 0 {
			cur.start = i
		}
		switch {
		case quote == 0 && c == '\\' && i+1 < len(s):
			i++
		case quote == '"' && c == '\\' && i+1 < len(s):
			i++
		case quote == 0 && (c == '"' || c == '\''):
			quote = c
		case quote != 0 && c == quote:
			quote = 0
		case quote == 0 && c == '=' && cur.eq < 0:
			cur.eq = i
		}
		cur.end = i + 1
	}
	flush()
	return out
}

// continuation returns the length of a line continuation (a backslash,
// optional blanks and a line break) at s[i], or 0.
func continuation(s string, i int) int {
	if s[i] != '\\' {
		return 0
	}
	j := i + 1
	for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
		j++
	}
	switch {
	case strings.HasPrefix(s[j:], "\r\n"):
		return j + 2 - i
	case strings.HasPrefix(s[j:], "\n"):
		return j + 1 - i
	}
	return 0
}
