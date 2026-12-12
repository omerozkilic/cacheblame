package render

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/omerozkilic/cacheblame/pkg/report"
)

const (
	noBaselineLine  = "no baseline yet: this build was recorded and the next build of this target will be compared with it"
	notRecordedLine = "no baseline: this build was not recorded, so the next build cannot be compared with it"
)

// firstRunLine is the headline of a first run: whether the next build will
// be compared with this one depends on whether this one was recorded (a
// build report without a fingerprint id was not).
func firstRunLine(r *report.Report) string {
	if notRecorded(r) {
		return notRecordedLine
	}
	return noBaselineLine
}

func notRecorded(r *report.Report) bool { return r.Build != nil && r.Build.Fingerprint == "" }

// buildText writes a build or explain report: a headline, the causes (or,
// on a first run, the lint findings) as v0.1 finding blocks, the notices and
// a closing line. Sections are separated by one blank line.
func buildText(w io.Writer, r *report.Report, opt Options) error {
	firstRun := r.Baseline == nil || r.Baseline.Kind == report.BaselineNone
	var sections []string

	var head strings.Builder
	switch {
	case r.Status == report.StatusHit:
		head.WriteString(hitLine(r))
		head.WriteString("\n")
	case r.Status == report.StatusBuildFailed:
		head.WriteString(stepLine("build failed", r.FailedStep))
		head.WriteString("\n")
		if r.FirstMiss != nil && (r.FailedStep == nil || r.FirstMiss.Step != r.FailedStep.Step) {
			head.WriteString("  " + stepLine("first cache miss", r.FirstMiss) + "\n")
		}
		if firstRun {
			head.WriteString("  " + firstRunLine(r) + "\n")
		}
	case firstRun:
		head.WriteString(firstRunLine(r) + "\n")
	default:
		head.WriteString(stepLine("cache miss", r.FirstMiss))
		head.WriteString("\n")
	}
	if !firstRun && r.Status != report.StatusHit {
		head.WriteString("  " + comparedLine(r.Baseline) + "\n")
	}
	sections = append(sections, head.String())

	if firstRun {
		for _, f := range r.Findings {
			var b strings.Builder
			writeFinding(&b, f, "", opt)
			sections = append(sections, b.String())
		}
	} else {
		for _, c := range r.Causes {
			var b strings.Builder
			writeFinding(&b, c.Finding, " ("+string(c.Confidence)+")", opt)
			sections = append(sections, b.String())
		}
	}

	var notices strings.Builder
	for _, n := range r.Notices {
		if firstRun && n.Kind == report.NoticeNoBaseline && !notRecorded(r) {
			continue // said by the headline
		}
		fmt.Fprintf(&notices, "notice: %s\n", n.Message)
	}
	if notices.Len() > 0 {
		sections = append(sections, notices.String())
	}

	switch {
	case firstRun && r.Status != report.StatusHit:
		sections = append(sections, summaryLine(r)+"\n")
	case r.Consequences != nil:
		sections = append(sections, rerunLine(r)+"\n")
	}

	_, err := io.WriteString(w, strings.Join(sections, "\n"))
	return err
}

func hitLine(r *report.Report) string {
	if r.Trace == nil {
		return "all steps cached"
	}
	return "all " + plural(r.Trace.Steps, "step") + " cached"
}

// stepLine is "<what> at step <n> of <of> (stage <stage>), <file>:<line>  <instruction>".
func stepLine(what string, s *report.StepRef) string {
	if s == nil {
		return what
	}
	return fmt.Sprintf("%s at step %d of %d (stage %s), %s:%d  %s",
		what, s.Step, s.Of, s.Stage, s.Location.File, s.Location.Line, s.Instruction)
}

// comparedLine says which build the report compared with.
func comparedLine(bl *report.Baseline) string {
	line := "compared with the previous build of this target"
	if bl.Builder != nil && bl.Builder.Name != "" {
		line += " on builder " + bl.Builder.Name
	}
	var details []string
	if bl.Source != nil && bl.Source.Commit != "" {
		details = append(details, bl.Source.Commit[:min(7, len(bl.Source.Commit))])
	}
	if t, err := time.Parse(time.RFC3339, bl.CreatedAt); err == nil {
		details = append(details, t.UTC().Format("2006-01-02 15:04")+" UTC")
	}
	if len(details) > 0 {
		line += " (" + strings.Join(details, ", ") + ")"
	}
	if bl.TiedBy == "" {
		line += " (not tied to the imported cache)"
	}
	return line
}

// rerunLine is "re-ran <k> steps in <s> stages (<steps>)", followed by the
// estimated loss when the report has one. The steps are the first miss and
// the re-run steps.
func rerunLine(r *report.Report) string {
	c := r.Consequences
	var steps []int
	var stages []string
	if r.FirstMiss != nil {
		steps = append(steps, r.FirstMiss.Step)
		stages = append(stages, r.FirstMiss.Stage)
	}
	steps = append(steps, c.RerunSteps...)
	slices.Sort(steps)
	steps = slices.Compact(steps)
	if len(c.Stages) > 0 {
		stages = c.Stages
	} else {
		for _, s := range c.Steps {
			if !slices.Contains(stages, s.Stage) {
				stages = append(stages, s.Stage)
			}
		}
	}
	nums := make([]string, len(steps))
	for i, s := range steps {
		nums[i] = strconv.Itoa(s)
	}
	line := fmt.Sprintf("re-ran %s in %s (%s)",
		plural(len(steps), "step"), plural(len(stages), "stage"), strings.Join(nums, ", "))
	if l := r.EstimatedLoss; l != nil {
		if d := textDuration(l.DurationMs); d == "0s" {
			line += "; estimated loss under 1s"
		} else {
			line += "; estimated loss up to " + d
		}
		if c := l.Cost; c != nil {
			line += fmt.Sprintf(" (up to %s %s at %s %s per minute)",
				formatMoney(c.Amount), c.Currency, formatMoney(c.PricePerMinute), c.Currency)
		}
	}
	return line
}

// textDuration formats ms as whole seconds, rounded half up as in
// report.FormatDuration: 39s, 1m5s, 1h0m2s.
func textDuration(ms int64) string {
	s := (max(ms, 0) + 500) / 1000
	return (time.Duration(s) * time.Second).String()
}

// formatMoney writes an amount with at most 6 decimals and no trailing zeros.
func formatMoney(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
