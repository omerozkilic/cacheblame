package render

import (
	"fmt"
	"io"
	"strings"

	"github.com/omerozkilic/cacheblame/pkg/report"
)

// ANSI SGR sequences used when Options.Color is set.
const (
	ansiReset  = "\x1b[0m"
	ansiBold   = "\x1b[1m"
	ansiRed    = "\x1b[31m"
	ansiYellow = "\x1b[33m"
	ansiCyan   = "\x1b[36m"
)

// Text writes r in the human-readable layout: one block per finding, then
// one line per notice, then a summary line. Only the severity word and the
// code are coloured, and only when opt.Color is set.
//
// Build and explain reports (Mode set) use the build layout instead (see
// buildText).
func Text(w io.Writer, r *report.Report, opt Options) error {
	if r.Mode != "" {
		return buildText(w, r, opt)
	}
	var b strings.Builder
	for _, f := range r.Findings {
		writeFinding(&b, f, "", opt)
		b.WriteString("\n")
	}
	for _, n := range r.Notices {
		fmt.Fprintf(&b, "notice: %s\n", n.Message)
	}
	if len(r.Notices) > 0 {
		b.WriteString("\n")
	}
	b.WriteString(summaryLine(r))
	b.WriteString("\n")
	_, err := io.WriteString(w, b.String())
	return err
}

// writeFinding writes the block of one finding or cause; suffix is appended
// to the title line.
func writeFinding(b *strings.Builder, f report.Finding, suffix string, opt Options) {
	fmt.Fprintf(b, "%s:%d  %s  %s  %s%s\n",
		f.Location.File, f.Location.Line,
		paint(opt.Color, severityColor(f.Severity), string(f.Severity)),
		paint(opt.Color, ansiBold, f.Code),
		f.Title, suffix)
	fmt.Fprintf(b, "  %s\n", f.Summary)
	if f.Fix != nil {
		review := ", review required"
		if f.Fix.Safe {
			review = ""
		}
		fmt.Fprintf(b, "  fix (%s%s): %s\n", f.Fix.Kind, review, f.Fix.Description)
	}
	fmt.Fprintf(b, "  docs: %s\n", f.Docs)
}

func summaryLine(r *report.Report) string {
	s := r.Summary
	if s.Findings == 0 {
		return "No findings in " + r.Inputs.Dockerfile
	}
	var parts []string
	for _, c := range []struct {
		n    int
		word string
	}{
		{s.BySeverity.Error, "error"},
		{s.BySeverity.Warning, "warning"},
		{s.BySeverity.Note, "note"},
	} {
		if c.n > 0 {
			parts = append(parts, plural(c.n, c.word))
		}
	}
	line := plural(s.Findings, "finding")
	if len(parts) > 0 {
		line += " (" + strings.Join(parts, ", ") + ")"
	}
	return line + " in " + r.Inputs.Dockerfile
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func severityColor(s report.Severity) string {
	switch s {
	case report.SeverityError:
		return ansiRed
	case report.SeverityWarning:
		return ansiYellow
	case report.SeverityNote:
		return ansiCyan
	}
	return ""
}

func paint(on bool, code, s string) string {
	if !on || code == "" {
		return s
	}
	return code + s + ansiReset
}
