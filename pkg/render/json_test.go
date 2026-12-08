package render_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/internal/testutil/golden"
	"github.com/omerozkilic/cacheblame/internal/testutil/reportschema"
	"github.com/omerozkilic/cacheblame/pkg/render"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

// loadFixture decodes a report fixture from pkg/report/testdata.
func loadFixture(t *testing.T, name string) (*report.Report, []byte) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "report", "testdata", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return reportschema.DecodeStrict(t, data), data
}

// compact marshals r without indentation so that reports can be compared
// independently of how their raw evidence was formatted.
func compact(t *testing.T, r *report.Report) []byte {
	t.Helper()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestJSONGolden(t *testing.T) {
	for _, name := range []string{"clean", "all-codes"} {
		t.Run(name, func(t *testing.T) {
			in, _ := loadFixture(t, name)
			var buf bytes.Buffer
			if err := render.JSON(&buf, in, render.Options{}); err != nil {
				t.Fatal(err)
			}
			got := buf.Bytes()
			golden.Assert(t, filepath.Join("testdata", "json", name+".golden"), got)
			reportschema.Validate(t, got)
			out := reportschema.DecodeStrict(t, got)
			if a, b := compact(t, out), compact(t, in); !bytes.Equal(a, b) {
				t.Errorf("round trip changed the report:\n got: %s\nwant: %s", a, b)
			}
		})
	}
}

func TestJSONKeepsInstructionCharacters(t *testing.T) {
	r := report.New("lint", report.Tool{Name: "cacheblame", Version: "dev"})
	r.Findings = append(r.Findings, report.Finding{
		Code:       "CB500",
		Title:      "Whole build context copied before dependency install",
		Severity:   report.SeverityWarning,
		Confidence: report.ConfidencePossible,
		Summary:    "RUN make deps && echo <done> > /tmp/x",
		Location:   report.Location{File: "Dockerfile", Line: 1, EndLine: 1},
		Docs:       "https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB500.md",
	})
	r.Finalize()
	var buf bytes.Buffer
	if err := render.JSON(&buf, r, render.Options{}); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "RUN make deps && echo <done> > /tmp/x") {
		t.Errorf("summary was escaped:\n%s", out)
	}
	if !strings.HasSuffix(out, "}\n") {
		t.Errorf("output does not end with a single newline: %q", out[max(0, len(out)-10):])
	}
}
