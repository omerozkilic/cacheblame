package render

import (
	"fmt"
	"io"
	"strings"

	"github.com/omerozkilic/cacheblame/pkg/report"
)

// Markdown writes r as GitHub-flavoured Markdown for job summaries and pull
// request comments. It carries the same facts as Text, in the same order.
//
// Everything that came from a build or a repository (paths, instructions,
// titles, summaries) is untrusted in a comment that other people read: it is
// shown in code spans or escaped, so it cannot add headings, links or HTML,
// break a list or ping anybody.
func Markdown(w io.Writer, r *report.Report, _ Options) error {
	var b strings.Builder
	if r.Mode == "" {
		markdownLint(&b, r)
	} else {
		markdownBuild(&b, r)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func markdownLint(b *strings.Builder, r *report.Report) {
	b.WriteString("### cacheblame: " + mdText(summaryLine(r)) + "\n")
	for _, f := range r.Findings {
		b.WriteString("\n")
		mdFinding(b, f, "")
	}
	mdNotices(b, r, false)
}

func markdownBuild(b *strings.Builder, r *report.Report) {
	firstRun := r.Baseline == nil || r.Baseline.Kind == report.BaselineNone
	var head, sub []string
	switch {
	case r.Status == report.StatusHit:
		head = append(head, hitLine(r))
	case r.Status == report.StatusBuildFailed:
		head = append(head, mdStep("build failed", r.FailedStep))
		if r.FirstMiss != nil && (r.FailedStep == nil || r.FirstMiss.Step != r.FailedStep.Step) {
			sub = append(sub, mdStep("first cache miss", r.FirstMiss))
		}
		if firstRun {
			sub = append(sub, mdText(firstRunLine(r)))
		}
	case firstRun:
		head = append(head, firstRunLine(r))
	default:
		head = append(head, mdStep("cache miss", r.FirstMiss))
	}
	if !firstRun && r.Status != report.StatusHit {
		sub = append(sub, mdText(comparedLine(r.Baseline)))
	}
	b.WriteString("### cacheblame: " + strings.Join(head, " ") + "\n")
	for _, s := range sub {
		b.WriteString("\n" + s + "\n")
	}

	if firstRun {
		for _, f := range r.Findings {
			b.WriteString("\n")
			mdFinding(b, f, "")
		}
	} else {
		for _, c := range r.Causes {
			b.WriteString("\n")
			mdFinding(b, c.Finding, " ("+string(c.Confidence)+")")
		}
	}
	mdNotices(b, r, firstRun)

	switch {
	case firstRun && r.Status != report.StatusHit:
		b.WriteString("\n" + mdText(summaryLine(r)) + "\n")
	case r.Consequences != nil:
		b.WriteString("\n" + mdText(rerunLine(r)) + "\n")
	}
}

func mdNotices(b *strings.Builder, r *report.Report, firstRun bool) {
	var lines []string
	for _, n := range r.Notices {
		if firstRun && n.Kind == report.NoticeNoBaseline && !notRecorded(r) {
			continue // said by the headline
		}
		lines = append(lines, "> **notice:** "+mdText(n.Message))
	}
	if len(lines) > 0 {
		b.WriteString("\n" + strings.Join(lines, "\n>\n") + "\n")
	}
}

// mdStep is stepLine with the untrusted parts in code spans.
func mdStep(what string, s *report.StepRef) string {
	if s == nil {
		return what
	}
	return fmt.Sprintf("%s at step %d of %d (stage %s), %s  %s",
		what, s.Step, s.Of, mdCode(s.Stage),
		mdCode(fmt.Sprintf("%s:%d", s.Location.File, s.Location.Line)), mdCode(s.Instruction))
}

// mdFinding writes one finding or cause as a bold title line followed by
// its summary, fix and docs link.
func mdFinding(b *strings.Builder, f report.Finding, suffix string) {
	fmt.Fprintf(b, "**%s** `%s` %s%s  \n", f.Severity, f.Code, mdText(f.Title), suffix)
	fmt.Fprintf(b, "%s  \n", mdCode(fmt.Sprintf("%s:%d", f.Location.File, f.Location.Line)))
	fmt.Fprintf(b, "%s\n\n", mdText(f.Summary))
	if f.Fix != nil {
		review := ", review required"
		if f.Fix.Safe {
			review = ""
		}
		fmt.Fprintf(b, "- fix (%s%s): %s\n", mdText(string(f.Fix.Kind)), review, mdText(f.Fix.Description))
	}
	fmt.Fprintf(b, "- docs: <%s>\n", strings.NewReplacer(">", "%3E", " ", "%20", "\n", "").Replace(f.Docs))
}

// mdCode puts s in a code span that no content of s can close.
func mdCode(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	fence := "`"
	for strings.Contains(s, fence) {
		fence += "`"
	}
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") {
		s = " " + s + " "
	}
	return fence + s + fence
}

var mdEscaper = strings.NewReplacer(
	"\\", "\\\\", "`", "\\`", "*", "\\*", "_", "\\_", "[", "\\[", "]", "\\]",
	"<", "&lt;", ">", "&gt;", "|", "\\|", "#", "\\#", "!", "\\!",
	"@", "@\u200b", "\r", "", "\n", " ",
)

// mdText escapes s so it renders as the same plain text on one line.
func mdText(s string) string { return mdEscaper.Replace(s) }
