package report_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/omerozkilic/cacheblame/internal/testutil/reportschema"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

func TestNewEmitsEmptyArrays(t *testing.T) {
	r := report.New("lint", report.Tool{Name: "cacheblame", Version: "v0.1.0"})
	if r.Kind != report.Kind || r.SchemaVersion != report.SchemaVersion || r.Command != "lint" {
		t.Errorf("envelope = %q, %d, %q", r.Kind, r.SchemaVersion, r.Command)
	}
	r.Finalize()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"findings":[]`, `"notices":[]`} {
		if !bytes.Contains(data, []byte(want)) {
			t.Errorf("output lacks %s: %s", want, data)
		}
	}
	reportschema.Validate(t, data)
}

func loc(file string, line int) report.Location {
	return report.Location{File: file, Line: line, EndLine: line}
}

func TestFinalize(t *testing.T) {
	r := report.New("lint", report.Tool{Name: "cacheblame", Version: "dev"})
	r.Findings = []report.Finding{
		{Code: "CB010", Severity: report.SeverityNote, Summary: "b", Location: loc(".dockerignore", 1)},
		{Code: "CB502", Severity: report.SeverityWarning, Summary: "a", Location: loc("Dockerfile", 9)},
		{Code: "CB501", Severity: report.SeverityWarning, Summary: "a", Location: loc("Dockerfile", 4)},
		{Code: "CB500", Severity: report.SeverityError, Summary: "z", Location: loc("Dockerfile", 4)},
		{Code: "CB010", Severity: report.SeverityWarning, Summary: "a", Location: loc(".dockerignore", 1)},
		{Code: "CB502", Severity: report.SeverityNote, Summary: "a", Location: loc("Dockerfile", 10)},
	}
	r.Finalize()

	type key struct {
		file    string
		line    int
		code    string
		summary string
	}
	var got []key
	for _, f := range r.Findings {
		got = append(got, key{f.Location.File, f.Location.Line, f.Code, f.Summary})
	}
	want := []key{
		{".dockerignore", 1, "CB010", "a"},
		{".dockerignore", 1, "CB010", "b"},
		{"Dockerfile", 4, "CB500", "z"},
		{"Dockerfile", 4, "CB501", "a"},
		{"Dockerfile", 9, "CB502", "a"},
		{"Dockerfile", 10, "CB502", "a"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("order = %v\nwant    %v", got, want)
	}
	wantSummary := report.Summary{Findings: 6, BySeverity: report.SeverityCounts{Error: 1, Warning: 3, Note: 2}}
	if r.Summary != wantSummary {
		t.Errorf("summary = %+v, want %+v", r.Summary, wantSummary)
	}
	if r.Status != report.StatusFindings {
		t.Errorf("status = %q, want %q", r.Status, report.StatusFindings)
	}

	clean := report.New("lint", report.Tool{Name: "cacheblame", Version: "dev"})
	clean.Finalize()
	if clean.Status != report.StatusClean {
		t.Errorf("empty report status = %q, want %q", clean.Status, report.StatusClean)
	}
	if clean.Summary != (report.Summary{}) {
		t.Errorf("empty report summary = %+v", clean.Summary)
	}
}

func TestSeverityRank(t *testing.T) {
	tests := map[report.Severity]int{
		report.SeverityNote:    1,
		report.SeverityWarning: 2,
		report.SeverityError:   3,
		"critical":             0,
		"":                     0,
	}
	for sev, want := range tests {
		if got := sev.Rank(); got != want {
			t.Errorf("Severity(%q).Rank() = %d, want %d", sev, got, want)
		}
	}
}

// TestRoundTrip checks that the fixtures decode into the Go types and encode
// back to the same bytes, so the types carry every documented field with the
// documented name and omitempty behaviour.
func TestRoundTrip(t *testing.T) {
	for _, name := range append([]string{"clean.json", "all-codes.json"}, buildFixtures...) {
		t.Run(name, func(t *testing.T) {
			data := readFixture(t, name)
			r := reportschema.DecodeStrict(t, data)
			var buf bytes.Buffer
			enc := json.NewEncoder(&buf)
			enc.SetEscapeHTML(false)
			enc.SetIndent("", "  ")
			if err := enc.Encode(r); err != nil {
				t.Fatal(err)
			}
			if got := buf.String(); got != string(data) {
				t.Errorf("round trip changed the report:\n%s", got)
			}
		})
	}
}

// TestFinalizeKeepsFixtures checks that the fixtures are in Finalize's order
// and carry the summary and status Finalize computes.
func TestFinalizeKeepsFixtures(t *testing.T) {
	for _, name := range append([]string{"clean.json", "all-codes.json"}, buildFixtures...) {
		t.Run(name, func(t *testing.T) {
			r := reportschema.DecodeStrict(t, readFixture(t, name))
			want := *r
			want.Findings = slices.Clone(r.Findings)
			want.Causes = slices.Clone(r.Causes)
			r.Finalize()
			if !reflect.DeepEqual(*r, want) {
				t.Errorf("Finalize changed the fixture: summary %+v status %q", r.Summary, r.Status)
			}
		})
	}
}

func TestLintReportUnchanged(t *testing.T) {
	r := report.New("lint", report.Tool{Name: "cacheblame", Version: "dev"})
	r.Findings = []report.Finding{{Code: "CB010", Severity: report.SeverityNote, Location: loc(".dockerignore", 1)}}
	r.Finalize()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"mode", "causes", "build", "baseline", "trace", "firstMiss", "consequences", "estimatedLoss"} {
		if _, ok := doc[key]; ok {
			t.Errorf("lint report has %q: %s", key, data)
		}
	}
	for _, key := range []string{"causes", "causesBySeverity"} {
		if _, ok := doc["summary"].(map[string]any)[key]; ok {
			t.Errorf("lint summary has %q: %s", key, data)
		}
	}
	for _, key := range []string{"target", "platform", "buildArgs"} {
		if _, ok := doc["inputs"].(map[string]any)[key]; ok {
			t.Errorf("lint inputs have %q: %s", key, data)
		}
	}
	if r.Status != report.StatusFindings {
		t.Errorf("status = %q, want %q", r.Status, report.StatusFindings)
	}
}

func cause(step int, code string, sev report.Severity, l report.Location, summary string) report.Cause {
	return report.Cause{
		Finding: report.Finding{Code: code, Severity: sev, Confidence: report.ConfidenceLikely, Summary: summary, Location: l},
		Step:    step,
	}
}

func TestFinalizeBuildCounts(t *testing.T) {
	r := report.New("build", report.Tool{Name: "cacheblame", Version: "dev"})
	r.Mode = report.ModeSimple
	r.Status = report.StatusMiss
	r.Causes = []report.Cause{
		cause(8, "CB101", report.SeverityNote, loc("Dockerfile", 10), "a"),
		cause(5, "CB900", report.SeverityWarning, loc("Dockerfile", 6), "a"),
		cause(5, "CB001", report.SeverityNote, loc("Dockerfile", 6), "a"),
	}
	r.Finalize()
	if r.Status != report.StatusMiss {
		t.Errorf("status = %q, want %q", r.Status, report.StatusMiss)
	}
	if r.Summary.Causes == nil || *r.Summary.Causes != 3 {
		t.Errorf("summary.causes = %v, want 3", r.Summary.Causes)
	}
	want := report.SeverityCounts{Error: 0, Warning: 1, Note: 2}
	if r.Summary.CausesBySeverity == nil || *r.Summary.CausesBySeverity != want {
		t.Errorf("summary.causesBySeverity = %+v, want %+v", r.Summary.CausesBySeverity, want)
	}
	if r.Summary.Findings != 0 || r.Summary.BySeverity != (report.SeverityCounts{}) {
		t.Errorf("findings summary counts causes: %+v", r.Summary)
	}
	var order []string
	for _, c := range r.Causes {
		order = append(order, c.Code)
	}
	if !slices.Equal(order, []string{"CB001", "CB900", "CB101"}) {
		t.Errorf("cause order = %v", order)
	}

	empty := report.New("build", report.Tool{Name: "cacheblame", Version: "dev"})
	empty.Mode = report.ModeSimple
	empty.Status = report.StatusHit
	empty.Causes = []report.Cause{}
	empty.Finalize()
	if empty.Status != report.StatusHit {
		t.Errorf("status = %q, want %q", empty.Status, report.StatusHit)
	}
	data, err := json.Marshal(empty)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"causes":[]`, `"mode":"simple"`, `"causes":0`} {
		if !bytes.Contains(data, []byte(want)) {
			t.Errorf("output lacks %s: %s", want, data)
		}
	}
	reportschema.Validate(t, data)
}

func TestSortCauses(t *testing.T) {
	cs := []report.Cause{
		cause(6, "CB001", report.SeverityNote, loc("Dockerfile", 7), "a"),
		cause(5, "CB100", report.SeverityNote, loc("Dockerfile", 3), "a"),
		cause(5, "CB001", report.SeverityNote, loc("Dockerfile", 6), "b"),
		cause(5, "CB001", report.SeverityNote, loc("Dockerfile", 6), "a"),
		cause(5, "CB001", report.SeverityNote, loc("Dockerfile", 2), "z"),
		cause(5, "CB001", report.SeverityNote, loc(".dockerignore", 9), "z"),
	}
	report.SortCauses(cs)
	type key struct {
		step    int
		code    string
		file    string
		line    int
		summary string
	}
	var got []key
	for _, c := range cs {
		got = append(got, key{c.Step, c.Code, c.Location.File, c.Location.Line, c.Summary})
	}
	want := []key{
		{5, "CB001", ".dockerignore", 9, "z"},
		{5, "CB001", "Dockerfile", 2, "z"},
		{5, "CB001", "Dockerfile", 6, "a"},
		{5, "CB001", "Dockerfile", 6, "b"},
		{5, "CB100", "Dockerfile", 3, "a"},
		{6, "CB001", "Dockerfile", 7, "a"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("order = %v\nwant    %v", got, want)
	}
}
