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
	const want = " (want never, any, severity:<note|warning|error>, code:CBnnn, miss-before-step:N or unknown)"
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
		{[]string{"miss-before-step:0"}, `unknown --fail-on term "miss-before-step:0"` + want},
		{[]string{"miss-before-step:-2"}, `unknown --fail-on term "miss-before-step:-2"` + want},
		{[]string{"miss-before-step:x"}, `unknown --fail-on term "miss-before-step:x"` + want},
		{[]string{"miss-before-step:"}, `unknown --fail-on term "miss-before-step:"` + want},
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

func cause(code string, sev report.Severity, step int) report.Cause {
	return report.Cause{Finding: finding(code, sev), Step: step}
}

func buildReport(status report.Status, cs ...report.Cause) *report.Report {
	r := report.New("build", report.Tool{Name: "cacheblame", Version: "test"})
	r.Mode = report.ModeSimple
	r.Causes = append(r.Causes, cs...)
	r.Finalize()
	r.Status = status
	return r
}

func TestExitCodeCauses(t *testing.T) {
	tests := []struct {
		name   string
		report *report.Report
		policy []string
		want   int
	}{
		{"warning cause violates severity", buildReport(report.StatusMiss, cause("CB001", report.SeverityWarning, 3)),
			[]string{"severity:warning"}, policy.ExitPolicy},
		{"code matches cause", buildReport(report.StatusMiss, cause("CB001", report.SeverityNote, 3)),
			[]string{"code:CB001"}, policy.ExitPolicy},
		{"unknown matches CB900 cause", buildReport(report.StatusMiss, cause("CB900", report.SeverityWarning, 2)),
			[]string{"unknown"}, policy.ExitUnknown},
		{"violating cause beats unknown", buildReport(report.StatusMiss,
			cause("CB900", report.SeverityWarning, 2), cause("CB002", report.SeverityWarning, 4)),
			[]string{"unknown", "code:CB002"}, policy.ExitPolicy},
		{"build failed beats violating cause", buildReport(report.StatusBuildFailed, cause("CB001", report.SeverityWarning, 3)),
			[]string{"any"}, policy.ExitBuildFailed},
		{"no fail-on", buildReport(report.StatusMiss,
			cause("CB900", report.SeverityWarning, 2), cause("CB001", report.SeverityError, 3)),
			nil, policy.ExitOK},
		{"cause below threshold", buildReport(report.StatusMiss, cause("CB001", report.SeverityNote, 3)),
			[]string{"severity:warning"}, policy.ExitOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := policy.ExitCode(tt.report, mustParse(t, tt.policy...)); got != tt.want {
				t.Errorf("ExitCode = %d, want %d", got, tt.want)
			}
		})
	}
	// Findings and causes are evaluated together: a CB900 cause plus a
	// violating lint finding still exits with the policy code.
	r := buildReport(report.StatusMiss, cause("CB900", report.SeverityWarning, 2))
	r.Findings = append(r.Findings, finding("CB502", report.SeverityWarning))
	if got := policy.ExitCode(r, mustParse(t, "unknown", "code:CB502")); got != policy.ExitPolicy {
		t.Errorf("finding with CB900 cause: ExitCode = %d, want %d", got, policy.ExitPolicy)
	}
}

func TestLintExitCodesUnchanged(t *testing.T) {
	// v0.1 lint reports carry no Mode and no causes; the table in
	// TestExitCode is the v0.1 contract. Re-check its lint rows with a
	// report produced exactly as lint produces it.
	r := report.New("lint", report.Tool{Name: "cacheblame", Version: "test"})
	r.Findings = append(r.Findings, finding("CB502", report.SeverityWarning), finding("CB010", report.SeverityNote))
	r.Finalize()
	if r.Causes != nil {
		t.Fatalf("lint report Causes = %v, want nil", r.Causes)
	}
	tests := []struct {
		policy []string
		want   int
	}{
		{nil, policy.ExitOK},
		{[]string{"never"}, policy.ExitOK},
		{[]string{"any"}, policy.ExitPolicy},
		{[]string{"severity:warning"}, policy.ExitPolicy},
		{[]string{"severity:error"}, policy.ExitOK},
		{[]string{"code:CB010"}, policy.ExitPolicy},
		{[]string{"code:CB500"}, policy.ExitOK},
		{[]string{"unknown"}, policy.ExitOK},
	}
	for _, tt := range tests {
		if got := policy.ExitCode(r, mustParse(t, tt.policy...)); got != tt.want {
			t.Errorf("lint %q: ExitCode = %d, want %d", tt.policy, got, tt.want)
		}
	}
}

func TestMissBeforeStep(t *testing.T) {
	missAt := func(step int) *report.Report {
		r := buildReport(report.StatusMiss)
		r.FirstMiss = &report.StepRef{Step: step, Of: 9}
		return r
	}
	pol := mustParse(t, "miss-before-step:3")
	for _, tc := range []struct {
		name string
		r    *report.Report
		want int
	}{
		{"step 1 is before 3", missAt(1), policy.ExitPolicy},
		{"step 2 is before 3", missAt(2), policy.ExitPolicy},
		{"step 3 is not before 3", missAt(3), policy.ExitOK},
		{"step 7", missAt(7), policy.ExitOK},
		{"no miss", buildReport(report.StatusHit), policy.ExitOK},
		{"build failed wins", func() *report.Report { r := missAt(1); r.Status = report.StatusBuildFailed; return r }(), policy.ExitBuildFailed},
		{"lint report has no first miss", report.New("lint", report.Tool{Name: "cacheblame", Version: "test"}), policy.ExitOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := policy.ExitCode(tc.r, pol); got != tc.want {
				t.Errorf("ExitCode = %d, want %d", got, tc.want)
			}
		})
	}
	if step, ok := pol.MissBefore(missAt(2)); !ok || step != 3 {
		t.Errorf("MissBefore = %d, %v, want 3, true", step, ok)
	}
	if _, ok := pol.MissBefore(missAt(5)); ok {
		t.Error("MissBefore reports a miss at step 5")
	}
	if _, ok := mustParse(t, "any").MissBefore(missAt(1)); ok {
		t.Error("MissBefore reports without the term")
	}
	// The smaller limit does not hide the larger one.
	if step, _ := mustParse(t, "miss-before-step:2,miss-before-step:6").MissBefore(missAt(4)); step != 6 {
		t.Errorf("MissBefore limit = %d, want 6", step)
	}
}
