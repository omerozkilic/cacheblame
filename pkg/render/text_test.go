package render_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/internal/testutil/golden"
	"github.com/omerozkilic/cacheblame/internal/testutil/reportschema"
	"github.com/omerozkilic/cacheblame/pkg/render"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

func loadFixture(t *testing.T, name string) *report.Report {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "report", "testdata", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return reportschema.DecodeStrict(t, data)
}

func renderText(t *testing.T, r *report.Report, opt render.Options) string {
	t.Helper()
	var buf bytes.Buffer
	if err := render.Text(&buf, r, opt); err != nil {
		t.Fatalf("Text: %v", err)
	}
	return buf.String()
}

func TestTextGolden(t *testing.T) {
	for _, tc := range []struct {
		golden  string
		fixture string
		opt     render.Options
	}{
		{"clean", "clean", render.Options{}},
		{"all-codes", "all-codes", render.Options{}},
		{"all-codes-color", "all-codes", render.Options{Color: true}},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			got := renderText(t, loadFixture(t, tc.fixture), tc.opt)
			golden.Assert(t, filepath.Join("testdata", "text", tc.golden+".golden"), []byte(got))
		})
	}
}

func TestTextPlurals(t *testing.T) {
	for _, tc := range []struct {
		counts report.SeverityCounts
		want   string
	}{
		{report.SeverityCounts{Warning: 1}, "1 finding (1 warning) in Dockerfile"},
		{report.SeverityCounts{Error: 1}, "1 finding (1 error) in Dockerfile"},
		{report.SeverityCounts{Note: 1}, "1 finding (1 note) in Dockerfile"},
		{report.SeverityCounts{Warning: 1, Note: 1}, "2 findings (1 warning, 1 note) in Dockerfile"},
		{report.SeverityCounts{Error: 2, Warning: 3, Note: 4}, "9 findings (2 errors, 3 warnings, 4 notes) in Dockerfile"},
		{report.SeverityCounts{Error: 1, Note: 2}, "3 findings (1 error, 2 notes) in Dockerfile"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			r := report.New("lint", report.Tool{Name: "cacheblame", Version: "dev"})
			r.Inputs.Dockerfile = "Dockerfile"
			sev := []report.Severity{}
			for range tc.counts.Error {
				sev = append(sev, report.SeverityError)
			}
			for range tc.counts.Warning {
				sev = append(sev, report.SeverityWarning)
			}
			for range tc.counts.Note {
				sev = append(sev, report.SeverityNote)
			}
			for i, s := range sev {
				r.Findings = append(r.Findings, report.Finding{
					Code: "CB500", Title: "t", Severity: s, Summary: "s",
					Location: report.Location{File: "Dockerfile", Line: i + 1, EndLine: i + 1},
				})
			}
			r.Finalize()
			lines := strings.Split(strings.TrimSuffix(renderText(t, r, render.Options{}), "\n"), "\n")
			if got := lines[len(lines)-1]; got != tc.want {
				t.Errorf("summary line = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTextNoColorHasNoEscapes(t *testing.T) {
	for _, name := range []string{"clean", "all-codes"} {
		got := renderText(t, loadFixture(t, name), render.Options{})
		if strings.Contains(got, "\x1b") {
			t.Errorf("%s: output contains an escape sequence:\n%s", name, got)
		}
	}
}

func TestTextColorOnlySeverityAndCode(t *testing.T) {
	got := renderText(t, loadFixture(t, "all-codes"), render.Options{Color: true})
	for _, want := range []string{
		"all-codes.Dockerfile:4  \x1b[33mwarning\x1b[0m  \x1b[1mCB500\x1b[0m  Whole build context copied before dependency install\n",
		"all-codes.Dockerfile:8  \x1b[36mnote\x1b[0m  \x1b[1mCB502\x1b[0m  Unpinned base image\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
	r := loadFixture(t, "all-codes")
	r.Findings[0].Severity = report.SeverityError
	r.Finalize()
	if got := renderText(t, r, render.Options{Color: true}); !strings.Contains(got, "\x1b[31merror\x1b[0m") {
		t.Errorf("error severity is not red:\n%s", got)
	}
}

func TestTextCleanWithNotices(t *testing.T) {
	r := loadFixture(t, "clean")
	r.Notices = []report.Notice{{Kind: report.NoticeParserWarning, Message: "empty continuation line"}}
	want := "notice: empty continuation line\n\nNo findings in Dockerfile\n"
	if got := renderText(t, r, render.Options{}); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
