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
	for _, name := range []string{"clean.json", "all-codes.json"} {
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
	for _, name := range []string{"clean.json", "all-codes.json"} {
		t.Run(name, func(t *testing.T) {
			r := reportschema.DecodeStrict(t, readFixture(t, name))
			want := *r
			want.Findings = slices.Clone(r.Findings)
			r.Finalize()
			if !reflect.DeepEqual(*r, want) {
				t.Errorf("Finalize changed the fixture: summary %+v status %q", r.Summary, r.Status)
			}
		})
	}
}
