// Package policy implements the --fail-on grammar and turns a report and a
// policy into a process exit code (ADR-0014). Every command and the GitHub
// Action share it, so the exit-code mapping is defined once.
package policy

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/omerozkilic/cacheblame/pkg/report"
)

// Exit codes (ARCHITECTURE §6, ADR-0014).
const (
	ExitOK          = 0 // ran successfully; no finding violates the policy
	ExitError       = 1 // cacheblame error; produced by the caller, never by ExitCode
	ExitPolicy      = 2 // at least one finding or cause violates the policy
	ExitUnknown     = 3 // a CB900 cause matched the "unknown" term
	ExitBuildFailed = 4 // the wrapped build failed
)

// codeUnknown is the code of a cache miss whose cause was not determined.
const codeUnknown = "CB900"

var codePattern = regexp.MustCompile(`^CB[0-9]{3}$`)

type termKind int

const (
	termAny termKind = iota
	termSeverity
	termCode
	termUnknown
	termMissBefore
)

type term struct {
	kind     termKind
	severity report.Severity // termSeverity only
	code     string          // termCode only
	step     int             // termMissBefore only
}

func (t term) matches(f report.Finding) bool {
	switch t.kind {
	case termAny:
		return true
	case termSeverity:
		return f.Severity.Rank() >= t.severity.Rank()
	case termCode:
		return f.Code == t.code
	case termUnknown:
		return f.Code == codeUnknown
	}
	return false
}

// Policy is a parsed --fail-on policy. The zero value is "never".
type Policy struct {
	terms []term
}

// Parse parses --fail-on values. Each value may hold comma-separated terms;
// terms are trimmed and must not be empty. nil or no values yield the
// default policy, "never", which cannot be combined with other terms.
func Parse(values []string) (Policy, error) {
	var p Policy
	sawNever, count := false, 0
	for _, v := range values {
		for raw := range strings.SplitSeq(v, ",") {
			s := strings.TrimSpace(raw)
			count++
			if s == "never" {
				sawNever = true
				continue
			}
			t, err := parseTerm(s)
			if err != nil {
				return Policy{}, err
			}
			p.terms = append(p.terms, t)
		}
	}
	if sawNever && count > 1 {
		return Policy{}, fmt.Errorf("--fail-on term %q cannot be combined with other terms", "never")
	}
	return p, nil
}

func parseTerm(s string) (term, error) {
	switch {
	case s == "any":
		return term{kind: termAny}, nil
	case s == "unknown":
		return term{kind: termUnknown}, nil
	case strings.HasPrefix(s, "severity:"):
		if sev := report.Severity(strings.TrimPrefix(s, "severity:")); sev.Rank() > 0 {
			return term{kind: termSeverity, severity: sev}, nil
		}
	case strings.HasPrefix(s, "code:"):
		if code := strings.TrimPrefix(s, "code:"); codePattern.MatchString(code) {
			return term{kind: termCode, code: code}, nil
		}
	case strings.HasPrefix(s, "miss-before-step:"):
		if n, err := strconv.Atoi(strings.TrimPrefix(s, "miss-before-step:")); err == nil && n >= 1 {
			return term{kind: termMissBefore, step: n}, nil
		}
	}
	return term{}, fmt.Errorf("unknown --fail-on term %q (want never, any, severity:<note|warning|error>, code:CBnnn, miss-before-step:N or unknown)", s)
}

// MissBefore reports whether r has a first cache miss at a step earlier than
// the limit of a miss-before-step term, and returns the largest such limit.
// A miss at step 2 of a build is worse than one at step 9: more of the build
// re-runs. Reports without a first miss (lint, hits) never match.
func (p Policy) MissBefore(r *report.Report) (limit int, ok bool) {
	if r.FirstMiss == nil {
		return 0, false
	}
	for _, t := range p.terms {
		if t.kind == termMissBefore && r.FirstMiss.Step < t.step {
			limit, ok = max(limit, t.step), true
		}
	}
	return limit, ok
}

// Violates reports whether any term of the policy matches f.
func (p Policy) Violates(f report.Finding) bool {
	for _, t := range p.terms {
		if t.matches(f) {
			return true
		}
	}
	return false
}

// ExitCode returns the exit code for r under p, with precedence
// ExitBuildFailed > ExitPolicy > ExitUnknown > ExitOK. Findings and causes
// (build and explain) are evaluated alike: one term covers both. A finding or
// cause matched only by the "unknown" term yields ExitUnknown; one matched by
// any other term yields ExitPolicy. ExitError is the caller's to produce and
// takes precedence over all of these.
func ExitCode(r *report.Report, p Policy) int {
	if r.Status == report.StatusBuildFailed {
		return ExitBuildFailed
	}
	code := ExitOK
	evaluate := func(f report.Finding) bool {
		for _, t := range p.terms {
			if !t.matches(f) {
				continue
			}
			if t.kind != termUnknown {
				return true
			}
			code = ExitUnknown
		}
		return false
	}
	if _, early := p.MissBefore(r); early {
		return ExitPolicy
	}
	for _, f := range r.Findings {
		if evaluate(f) {
			return ExitPolicy
		}
	}
	for _, c := range r.Causes {
		if evaluate(c.Finding) {
			return ExitPolicy
		}
	}
	return code
}
