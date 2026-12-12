package render_test

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/internal/testutil/golden"
	"github.com/omerozkilic/cacheblame/pkg/render"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

func renderMarkdown(t *testing.T, r *report.Report) string {
	t.Helper()
	var buf bytes.Buffer
	if err := render.Markdown(&buf, r, render.Options{}); err != nil {
		t.Fatalf("Markdown: %v", err)
	}
	return buf.String()
}

func TestMarkdownGolden(t *testing.T) {
	for _, name := range []string{"build-miss", "build-first-run", "build-failed", "build-hit", "clean", "all-codes"} {
		t.Run(name, func(t *testing.T) {
			got := renderMarkdown(t, textFixture(t, name))
			golden.Assert(t, filepath.Join("testdata", "markdown", name+".golden"), []byte(got))
			if strings.Contains(got, "\x1b") {
				t.Errorf("markdown contains an escape sequence:\n%s", got)
			}
		})
	}
}

// Text that came from a build (summaries, titles, paths) must not be able to
// ping people, inject HTML or break out of a table in a pull request comment.
func TestMarkdownNeutralisesUntrustedText(t *testing.T) {
	r := missReport()
	r.Causes = []report.Cause{{Finding: report.Finding{
		Code: "CB001", Severity: report.SeverityNote, Title: "File <b>changed</b>",
		Summary:    "ping @octocat | x\n# heading <script>alert(1)</script> `tick`",
		Location:   report.Location{File: "a|b`c.txt", Line: 3},
		Docs:       "https://example.test/CB001",
		Confidence: report.ConfidenceLikely,
	}}}
	got := renderMarkdown(t, r)
	for _, bad := range []string{"@octocat", "<script>", "<b>", "\n# heading"} {
		if strings.Contains(got, bad) {
			t.Errorf("markdown contains %q:\n%s", bad, got)
		}
	}
}
