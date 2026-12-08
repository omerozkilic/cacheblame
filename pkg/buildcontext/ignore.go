package buildcontext

import (
	"bufio"
	"bytes"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/moby/patternmatcher"
	"github.com/moby/patternmatcher/ignorefile"
)

// IgnoreFileCandidates returns the ignore files BuildKit v0.35.1 looks for, in
// order: "<dockerfilePath>.dockerignore", then ".dockerignore" at the root of
// contextDir. The first one that exists is used. Paths are slash-separated.
func IgnoreFileCandidates(contextDir, dockerfilePath string) []string {
	df := path.Clean(filepath.ToSlash(dockerfilePath))
	ctx := filepath.ToSlash(contextDir)
	return []string{df + ".dockerignore", path.Join(ctx, ".dockerignore")}
}

// Pattern is one pattern of an ignore file.
type Pattern struct {
	// Text is the cleaned pattern exactly as ignorefile.ReadAll returns it,
	// including a leading "!" for exclusions.
	Text string
	// Line is the 1-based line of the ignore file the pattern came from.
	Line int
	// Exclusion reports whether the pattern re-includes paths ("!pattern").
	Exclusion bool
}

// Ignore is a loaded ignore file.
type Ignore struct {
	// File is the display path of the ignore file, slash-separated.
	File string
	// Lines are the source lines, without line terminators and without a
	// leading UTF-8 byte order mark.
	Lines []string
	// Patterns are the effective patterns in file order.
	Patterns []Pattern

	m *matcher
}

// matcher serialises access to the patternmatcher, which compiles patterns
// lazily and is not safe for concurrent use.
type matcher struct {
	mu sync.Mutex
	pm *patternmatcher.PatternMatcher
}

func (m *matcher) matches(p string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pm.MatchesOrParentMatches(p)
}

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// LoadIgnore parses the ignore file src. file is the display path stored in
// the result. It fails when a line is too long to read or a pattern is
// invalid, as BuildKit would.
func LoadIgnore(file string, src []byte) (*Ignore, error) {
	texts, err := ignorefile.ReadAll(bytes.NewReader(src))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}

	// Re-scan with ignorefile's per-line rules to attach line numbers.
	ig := &Ignore{File: file}
	var lines []int
	sc := bufio.NewScanner(bytes.NewReader(src))
	for sc.Scan() {
		b := sc.Bytes()
		if len(ig.Lines) == 0 {
			b = bytes.TrimPrefix(b, utf8BOM)
		}
		raw := string(b)
		ig.Lines = append(ig.Lines, raw)
		if strings.HasPrefix(raw, "#") || strings.TrimSpace(raw) == "" {
			continue
		}
		lines = append(lines, len(ig.Lines))
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if len(lines) != len(texts) {
		return nil, fmt.Errorf("%s: internal error: %d patterns but %d pattern lines", file, len(texts), len(lines))
	}

	for i, t := range texts {
		ig.Patterns = append(ig.Patterns, Pattern{
			Text:      t,
			Line:      lines[i],
			Exclusion: strings.HasPrefix(t, "!"),
		})
	}
	pm, err := patternmatcher.New(texts)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	ig.m = &matcher{pm: pm}
	return ig, nil
}

// Excluded reports whether the slash-separated, context-relative path p (or
// one of its parents) is excluded from the build context. A nil Ignore
// excludes nothing.
func (ig *Ignore) Excluded(p string) (bool, error) {
	if ig == nil || ig.m == nil {
		return false, nil
	}
	return ig.m.matches(p)
}

// hasExclusions reports whether the ignore file re-includes paths with "!",
// in which case an excluded directory may still contain included paths.
func (ig *Ignore) hasExclusions() bool {
	return ig != nil && ig.m != nil && ig.m.pm.Exclusions()
}

// LastLine returns the number of lines of the ignore file (the append point
// for new patterns); 0 for an empty file or a nil Ignore.
func (ig *Ignore) LastLine() int {
	if ig == nil {
		return 0
	}
	return len(ig.Lines)
}

// Excludes reports whether the slash-separated path p (or one of its parents)
// matches patterns, as for COPY --exclude.
func Excludes(patterns []string, p string) (bool, error) {
	pm, err := patternmatcher.New(patterns)
	if err != nil {
		return false, err
	}
	return pm.MatchesOrParentMatches(p)
}
