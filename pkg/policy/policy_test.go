package policy_test

import (
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/policy"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

func finding(code string, sev report.Severity) report.Finding {
	return report.Finding{Code: code, Severity: sev}
}

func mustParse(t *testing.T, values ...string) policy.Policy {
	t.Helper()
	p, err := policy.Parse(values)
	if err != nil {
		t.Fatalf("Parse(%q) error: %v", values, err)
	}
	return p
}

func TestParseDefaultIsNever(t *testing.T) {
	all := []report.Finding{
		finding("CB500", report.SeverityError),
		finding("CB502", report.SeverityWarning),
		finding("CB010", report.SeverityNote),
		finding("CB900", report.SeverityError),
	}
	for name, values := range map[string][]string{"nil": nil, "empty": {}} {
		p, err := policy.Parse(values)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, f := range all {
			if p.Violates(f) {
				t.Errorf("%s: default policy violated by %s/%s", name, f.Code, f.Severity)
			}
		}
	}
	never := mustParse(t, "never")
	for _, f := range all {
		if never.Violates(f) {
			t.Errorf("never violated by %s/%s", f.Code, f.Severity)
		}
	}
}

func TestParseValid(t *testing.T) {
	tests := []struct {
		name   string
		values []string
		hit    report.Finding
		miss   *report.Finding
	}{
		{"any", []string{"any"}, finding("CB010", report.SeverityNote), nil},
		{"severity", []string{"severity:warning"}, finding("CB502", report.SeverityWarning),
			&report.Finding{Code: "CB010", Severity: report.SeverityNote}},
		{"code", []string{"code:CB502"}, finding("CB502", report.SeverityNote),
			&report.Finding{Code: "CB500", Severity: report.SeverityError}},
		{"comma-separated with spaces", []string{"severity:error, code:CB500"}, finding("CB500", report.SeverityNote),
			&report.Finding{Code: "CB502", Severity: report.SeverityWarning}},
		{"two values", []string{"severity:error", "code:CB500"}, finding("CB500", report.SeverityNote),
			&report.Finding{Code: "CB502", Severity: report.SeverityWarning}},
		{"unknown", []string{"unknown"}, finding("CB900", report.SeverityNote),
			&report.Finding{Code: "CB500", Severity: report.SeverityError}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := mustParse(t, tt.values...)
			if !p.Violates(tt.hit) {
				t.Errorf("%q: %s/%s should violate", tt.values, tt.hit.Code, tt.hit.Severity)
			}
			if tt.miss != nil && p.Violates(*tt.miss) {
				t.Errorf("%q: %s/%s should not violate", tt.values, tt.miss.Code, tt.miss.Severity)
			}
		})
	}
	// The second term of "severity:error, code:CB500" also matches errors.
	p := mustParse(t, "severity:error, code:CB500")
	if !p.Violates(finding("CB502", report.SeverityError)) {
		t.Error("severity:error term of a combined value should match an error")
	}
}

func TestParseErrors(t *testing.T) {
	const want = " (want never, any, severity:<note|warning|error>, code:CBnnn or unknown)"
	tests := []struct {
		values []string
		msg    string
	}{
		{[]string{""}, `unknown --fail-on term ""` + want},
		{[]string{"a,,b"}, `unknown --fail-on term "a"` + want},
		{[]string{"any,,any"}, `unknown --fail-on term ""` + want},
		{[]string{"any", " "}, `unknown --fail-on term ""` + want},
		{[]string{"severity:critical"}, `unknown --fail-on term "severity:critical"` + want},
		{[]string{"code:CB5"}, `unknown --fail-on term "code:CB5"` + want},
		{[]string{"cause:CB010"}, `unknown --fail-on term "cause:CB010"` + want},
		{[]string{"miss-before-step:3"}, `--fail-on term "miss-before-step:3" is not supported yet`},
		{[]string{"never,any"}, `--fail-on term "never" cannot be combined with other terms`},
		{[]string{"code:CB500", "never"}, `--fail-on term "never" cannot be combined with other terms`},
	}
	for _, tt := range tests {
		_, err := policy.Parse(tt.values)
		if err == nil {
			t.Errorf("Parse(%q) = nil error, want %q", tt.values, tt.msg)
			continue
		}
		if err.Error() != tt.msg {
			t.Errorf("Parse(%q) error = %q, want %q", tt.values, err.Error(), tt.msg)
		}
	}
}

func TestViolates(t *testing.T) {
	sevs := []report.Severity{report.SeverityNote, report.SeverityWarning, report.SeverityError}
	for _, threshold := range sevs {
		p := mustParse(t, "severity:"+string(threshold))
		for _, s := range sevs {
			want := s.Rank() >= threshold.Rank()
			if got := p.Violates(finding("CB500", s)); got != want {
				t.Errorf("severity:%s Violates(%s) = %v, want %v", threshold, s, got, want)
			}
		}
		if p.Violates(finding("CB500", report.Severity("bogus"))) {
			t.Errorf("severity:%s violated by an unknown severity", threshold)
		}
	}
	p := mustParse(t, "code:CB010")
	if !p.Violates(finding("CB010", report.SeverityNote)) {
		t.Error("code:CB010 should match CB010")
	}
	if p.Violates(finding("CB500", report.SeverityError)) {
		t.Error("code:CB010 should not match CB500")
	}
}

func TestExitCode(t *testing.T) {
	newReport := func(status report.Status, fs ...report.Finding) *report.Report {
		r := report.New("lint", report.Tool{Name: "cacheblame", Version: "test"})
		r.Findings = append(r.Findings, fs...)
		r.Finalize()
		if status != "" {
			r.Status = status
		}
		return r
	}
	tests := []struct {
		name   string
		report *report.Report
		policy []string
		want   int
	}{
		{"clean", newReport(""), []string{"any"}, policy.ExitOK},
		{"default policy", newReport("", finding("CB500", report.SeverityError)), nil, policy.ExitOK},
		{"warning violates", newReport("", finding("CB502", report.SeverityWarning)), []string{"severity:warning"}, policy.ExitPolicy},
		{"note below threshold", newReport("", finding("CB010", report.SeverityNote)), []string{"severity:warning"}, policy.ExitOK},
		{"build failed beats policy", newReport(report.StatusBuildFailed, finding("CB500", report.SeverityError)), []string{"any"}, policy.ExitBuildFailed},
		{"build failed without findings", newReport(report.StatusBuildFailed), nil, policy.ExitBuildFailed},
		{"unknown cause", newReport(report.StatusMiss, finding("CB900", report.SeverityWarning)), []string{"unknown"}, policy.ExitUnknown},
		{"unknown cause without unknown term", newReport(report.StatusMiss, finding("CB900", report.SeverityWarning)), []string{"code:CB500"}, policy.ExitOK},
		{"policy beats unknown", newReport(report.StatusMiss,
			finding("CB900", report.SeverityWarning), finding("CB500", report.SeverityWarning)),
			[]string{"unknown", "code:CB500"}, policy.ExitPolicy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := policy.ExitCode(tt.report, mustParse(t, tt.policy...)); got != tt.want {
				t.Errorf("ExitCode = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestExitCodeConstants(t *testing.T) {
	got := []int{policy.ExitOK, policy.ExitError, policy.ExitPolicy, policy.ExitUnknown, policy.ExitBuildFailed}
	for i, code := range got {
		if code != i {
			t.Errorf("exit code constant %d = %d", i, code)
		}
	}
}
