package analyze

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/codes"
	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/fingerprint"
	"github.com/omerozkilic/cacheblame/pkg/redact"
	"github.com/omerozkilic/cacheblame/pkg/report"
	"github.com/omerozkilic/cacheblame/pkg/store"
	"github.com/omerozkilic/cacheblame/pkg/trace"
)

// Input is everything Run needs to explain one build. Build-arg values are
// not part of it: they reach the analysis only as keyed digests in the
// fingerprints.
type Input struct {
	Command string // "build" or "explain"
	Tool    report.Tool
	Inputs  report.Inputs
	Build   report.Build

	// Current is the fingerprint of the build; Baseline the chosen
	// baseline (store.SelectBaseline), empty on a first run.
	Current  *fingerprint.Fingerprint
	Baseline store.Selection

	// Trace, Mapping and Roots describe what the build did; Trace may be
	// nil when no progress stream was read.
	Trace   *trace.BuildTrace
	Mapping trace.Mapping
	Roots   []trace.Root
	Plan    *dockerfile.Plan
	File    *dockerfile.File
	// Ignore is the context's current ignore file, nil when there is none.
	// The context rules read it.
	Ignore *buildcontext.Ignore

	// Lint holds the lint findings and LintNotices the lint notices; they
	// are reported only on a first run (design §5.5, D20).
	Lint        []report.Finding
	LintNotices []report.Notice

	// Failed reports that the build failed (a non-zero exit or a failed
	// history record), also when no mapped step failed.
	Failed bool
	// NoCache reports a --no-cache build: it gets a cache-disabled notice
	// and no causes.
	NoCache bool
	// Explain is set for explain; ChangedSinceBuild then lists the context
	// paths modified after the build completed, whose causes are possible.
	Explain           bool
	ChangedSinceBuild []string
	// Notices are added to the report as they are.
	Notices []report.Notice
}

// causeRule explains a miss root: it returns causes for the root's step
// and, for rules such as CB101, for steps that missed because of it.
type causeRule interface {
	Explain(c *ruleCtx, root trace.Root, d StepDiff) []report.Cause
}

// causeRules are applied to every miss root in order.
var causeRules = []causeRule{
	contextRule{},
	instructionRule{}, upstreamRule{},
}

// fallbackRule explains a root that no rule in causeRules explained
// (CB900). A root still unexplained adds an analysis-incomplete notice.
var fallbackRule causeRule = unknownRule{}

// ruleCtx is what rules see of one analysis.
type ruleCtx struct {
	in     *Input
	diffs  map[int]StepDiff         // by current step
	status map[int]trace.StepStatus // mapped steps by number
	roots  map[int]bool
}

// Notice and note texts.
const (
	noBaselineNote = "First build of this target, Dockerfile and platform seen by cacheblame on this machine; " +
		"the next build will be compared with this one."
	noBaselineMessage = "No earlier build to compare with (baseline: none). This build was recorded; " +
		"the next build of this target will be explained against it."
	notTiedMessage = "the baseline was built on another builder and shares no cache export with this build, " +
		"so it may not be the cache this build used; causes are possible, not likely"
	cacheDisabledMessage = "the build ran with --no-cache, so every step ran again; no causes are reported"
	lossNote             = "Time the re-run steps took in this build. Cache hits would have taken close to zero, " +
		"so this is an upper bound of the time a hit would have saved."
)

// Run explains one build (design §2.2, §5): its status, first miss, the
// causes of every miss root, the consequences and the estimated time loss.
// On a first run it reports the lint findings instead of causes.
func Run(in Input) *report.Report {
	r := report.New(in.Command, in.Tool)
	r.Mode = report.ModeSimple
	r.Inputs = in.Inputs
	b := in.Build
	r.Build = &b
	r.Notices = append(r.Notices, in.Notices...)

	c := &ruleCtx{in: &in, status: map[int]trace.StepStatus{}, roots: map[int]bool{}}
	for _, s := range in.Mapping.Steps {
		c.status[s.Step] = s
	}
	roots := slices.Clone(in.Roots)
	slices.SortFunc(roots, func(a, b trace.Root) int { return a.Step - b.Step })
	roots = slices.CompactFunc(roots, func(a, b trace.Root) bool { return a.Step == b.Step })
	for _, rt := range roots {
		c.roots[rt.Step] = true
	}

	r.Status = c.buildStatus()
	r.Trace = c.traceSummary()
	if len(roots) > 0 && in.Plan != nil {
		ref := c.stepRef(roots[0].Step)
		r.FirstMiss = &ref
	}
	if r.Status == report.StatusBuildFailed && in.Plan != nil {
		if s, ok := c.failedStep(); ok {
			ref := c.stepRef(s)
			r.FailedStep = &ref
		}
	}

	firstRun := in.Baseline.Baseline == nil
	if firstRun {
		r.Baseline = &report.Baseline{Kind: report.BaselineNone, Note: noBaselineNote}
		r.Notices = append(r.Notices, report.Notice{Kind: report.NoticeNoBaseline, Message: noBaselineMessage})
		r.Findings = append(r.Findings, in.Lint...)
		r.Notices = append(r.Notices, in.LintNotices...)
	} else {
		r.Baseline = baselineOf(in.Baseline, in.Build.CacheImports)
		r.Notices = append(r.Notices, in.Baseline.Notices...)
		if in.Baseline.TiedBy == "" && !hasNotice(r.Notices, report.NoticeBaselineNotTied) {
			r.Notices = append(r.Notices, report.Notice{Kind: report.NoticeBaselineNotTied, Message: notTiedMessage})
		}
	}
	if in.NoCache {
		r.Notices = append(r.Notices, report.Notice{Kind: report.NoticeCacheDisabled, Message: cacheDisabledMessage})
	}
	if in.Mapping.Unmapped > 0 {
		r.Notices = append(r.Notices, report.Notice{
			Kind: report.NoticeAnalysisIncomplete,
			Message: fmt.Sprintf("%d build step(s) could not be matched to a Dockerfile instruction; "+
				"they are left out of the analysis", in.Mapping.Unmapped),
		})
	}
	if len(in.ChangedSinceBuild) > 0 {
		r.Notices = append(r.Notices, report.Notice{
			Kind: report.NoticeContextChangedSinceBuild,
			Message: fmt.Sprintf("%d path(s) of the build context changed after the build completed, for example %s; "+
				"the working tree is not the tree that was built, so causes in the context are possible",
				len(in.ChangedSinceBuild), in.ChangedSinceBuild[0]),
		})
	}

	r.Causes = []report.Cause{}
	if !firstRun && !in.NoCache && in.Plan != nil {
		c.diffs = DiffSteps(in.Current, in.Baseline.Baseline)
		var unexplained []int
		for _, rt := range roots {
			causes := c.explain(rt, causeRules)
			if !explains(causes, rt.Step) && fallbackRule != nil {
				causes = append(causes, c.explain(rt, []causeRule{fallbackRule})...)
			}
			if !explains(causes, rt.Step) {
				unexplained = append(unexplained, rt.Step)
			}
			r.Causes = append(r.Causes, causes...)
		}
		if len(unexplained) > 0 {
			r.Notices = append(r.Notices, report.Notice{
				Kind:    report.NoticeAnalysisIncomplete,
				Message: "no cause was found for the miss at step " + joinInts(unexplained),
			})
		}
		if r.FirstMiss != nil {
			r.Consequences = c.consequences(r.FirstMiss.Step, r.Causes)
			r.EstimatedLoss = c.loss(r.FirstMiss.Step, r.Consequences.RerunSteps)
		}
	}
	r.Finalize()
	return r
}

// explain applies rules to root.
func (c *ruleCtx) explain(root trace.Root, rules []causeRule) []report.Cause {
	var out []report.Cause
	for _, rule := range rules {
		out = append(out, rule.Explain(c, root, c.diffs[root.Step])...)
	}
	return out
}

func explains(causes []report.Cause, step int) bool {
	return slices.ContainsFunc(causes, func(c report.Cause) bool { return c.Step == step })
}

func hasNotice(ns []report.Notice, kind string) bool {
	return slices.ContainsFunc(ns, func(n report.Notice) bool { return n.Kind == kind })
}

func joinInts(ns []int) string {
	s := make([]string, len(ns))
	for i, n := range ns {
		s[i] = fmt.Sprint(n)
	}
	return strings.Join(s, ", ")
}

// buildStatus returns the build's status: build-failed wins, then miss when a
// mapped step ran or a root exists, else hit.
func (c *ruleCtx) buildStatus() report.Status {
	missed := len(c.roots) > 0
	for _, s := range c.in.Mapping.Steps {
		if s.Failed {
			return report.StatusBuildFailed
		}
		if !s.Cached && !s.NotRun {
			missed = true
		}
	}
	switch {
	case c.in.Failed:
		return report.StatusBuildFailed
	case missed:
		return report.StatusMiss
	}
	return report.StatusHit
}

// traceSummary counts the mapped steps.
func (c *ruleCtx) traceSummary() *report.TraceSummary {
	if c.in.Trace == nil {
		return nil
	}
	ts := &report.TraceSummary{Source: c.in.Trace.Source, Steps: len(c.in.Mapping.Steps)}
	if ts.Source == "" {
		ts.Source = report.TraceSourceRawJSON
	}
	for _, s := range c.in.Mapping.Steps {
		switch {
		case s.Cached:
			ts.Cached++
		case s.NotRun:
			ts.NotRun++
		}
		if s.Failed {
			ts.Failed++
		}
	}
	ts.Executed = ts.Steps - ts.Cached - ts.NotRun
	if t := c.in.Trace; t.Started != nil && t.Completed != nil && t.Completed.After(*t.Started) {
		ts.DurationMs = t.Completed.Sub(*t.Started).Milliseconds()
		ts.Duration = report.FormatDuration(ts.DurationMs)
	}
	return ts
}

// baselineOf describes the chosen baseline record.
func baselineOf(sel store.Selection, imports []report.CacheRef) *report.Baseline {
	f := sel.Baseline
	bl := &report.Baseline{
		Kind:                     report.BaselinePreviousLocalBuild,
		ID:                       f.ID,
		CreatedAt:                normalizeTime(cmpOr(f.Build.CompletedAt, f.Build.StartedAt)),
		Source:                   f.Source,
		BuildRef:                 f.Build.Ref,
		TiedBy:                   sel.TiedBy,
		FingerprintSchemaVersion: f.SchemaVersion,
	}
	if f.Build.Builder != (report.Builder{}) {
		b := f.Build.Builder
		bl.Builder = &b
	}
	switch sel.TiedBy {
	case report.TiedBySameBuilder:
		bl.CacheSource = &report.CacheRef{Type: "builder", Name: f.Build.Builder.Name}
	case report.TiedByCacheExport:
		for _, e := range f.Build.CacheExports {
			if slices.ContainsFunc(imports, func(i report.CacheRef) bool {
				return e.Type == i.Type && e.Ref == i.Ref && e.Scope == i.Scope && e.Name == i.Name
			}) {
				ref := e
				ref.Mode = ""
				bl.CacheSource = &ref
				break
			}
		}
	}
	return bl
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// normalizeTime formats an RFC 3339 timestamp in UTC whole seconds, as the
// report's timestamps are; other strings are returned as they are.
func normalizeTime(s string) string {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return s
	}
	return t.UTC().Truncate(time.Second).Format(time.RFC3339)
}

// newCause returns a cause of the registered code at step, located at loc,
// with the code's title, default severity and documentation URL and
// confidence possible. The rule sets the summary, evidence and, through
// confidence, a higher confidence. An unregistered code is a programming
// error.
func newCause(code string, step int, loc report.Location) report.Cause {
	reg, ok := codes.Lookup(code)
	if !ok {
		panic("analyze: unregistered code " + code)
	}
	return report.Cause{
		Finding: report.Finding{
			Code:       reg.ID,
			Title:      reg.Title,
			Severity:   report.Severity(reg.DefaultSeverity),
			Confidence: report.ConfidencePossible,
			Location:   loc,
			Docs:       reg.DocsURL(),
		},
		Step: step,
	}
}

// confidence is the confidence of a cause found for step (design §5.6):
// likely when the baseline is tied and the step was mapped by provenance,
// possible otherwise, and possible for a step that reads the context when
// explain found context paths changed after the build.
func confidence(c *ruleCtx, step int) report.Confidence {
	s, ok := c.status[step]
	if !ok || c.in.Baseline.TiedBy == "" || s.Method != trace.MethodProvenance {
		return report.ConfidencePossible
	}
	if len(c.in.ChangedSinceBuild) > 0 && c.readsContext(step) {
		return report.ConfidencePossible
	}
	return report.ConfidenceLikely
}

// readsContext reports whether step is a COPY or ADD from the build
// context.
func (c *ruleCtx) readsContext(step int) bool {
	if s := c.currentStep(step); s != nil && s.Inputs != nil {
		return s.Inputs.Selection != nil || slices.ContainsFunc(s.Inputs.Sources, func(src fingerprint.Source) bool { return src.From == "context" })
	}
	st := c.planStep(step)
	return st != nil && st.Instr != nil && st.Instr.Copy != nil && st.Instr.Copy.From == ""
}

// currentStep returns the current fingerprint's record of step, or nil.
func (c *ruleCtx) currentStep(step int) *fingerprint.Step {
	if c.in.Current == nil {
		return nil
	}
	for i := range c.in.Current.Stages {
		st := &c.in.Current.Stages[i]
		for j := range st.Steps {
			if st.Steps[j].Step == step {
				return &st.Steps[j]
			}
		}
	}
	return nil
}

// planStep returns step n of the plan, or nil.
func (c *ruleCtx) planStep(n int) *dockerfile.Step {
	if c.in.Plan == nil || n < 1 || n > len(c.in.Plan.Steps) {
		return nil
	}
	return &c.in.Plan.Steps[n-1]
}

// location returns the Dockerfile location of step n.
func (c *ruleCtx) location(n int) report.Location {
	loc := report.Location{File: c.in.Inputs.Dockerfile}
	if st := c.planStep(n); st != nil {
		loc.Line, loc.EndLine = st.Location.StartLine, st.Location.EndLine
	}
	return loc
}

// stepRef describes step n of the plan: its position, its instruction as
// written with ARG, ENV and LABEL values masked, its location and, when it
// ran, its duration.
func (c *ruleCtx) stepRef(n int) report.StepRef {
	ref := report.StepRef{Step: n, Location: c.location(n)}
	if c.in.Plan != nil {
		ref.Of = c.in.Plan.Of
	}
	st := c.planStep(n)
	if st == nil {
		return ref
	}
	ref.Stage, ref.StageStep = st.StageName, st.StageStep
	if st.Instr != nil {
		ref.Instruction = maskedInstruction(st.Instr)
	} else {
		ref.Instruction = c.fromText(st.Location)
	}
	if s, ok := c.status[n]; ok {
		ref.DurationMs = s.DurationMs
	}
	return ref
}

// fromText returns a FROM instruction as written, on one line.
func (c *ruleCtx) fromText(r dockerfile.Range) string {
	if c.in.File == nil {
		return "FROM"
	}
	lines := c.in.File.Lines
	lo, hi := max(r.StartLine, 1), min(r.EndLine, len(lines))
	if lo > hi {
		return "FROM"
	}
	esc := string(c.in.File.Escape)
	if esc == "\x00" || esc == "" {
		esc = `\`
	}
	parts := make([]string, 0, hi-lo+1)
	for _, l := range lines[lo-1 : hi] {
		parts = append(parts, strings.TrimSuffix(strings.TrimSpace(l), esc))
	}
	return redact.Credentials(strings.Join(strings.Fields(strings.Join(parts, " ")), " "))
}

// maskedInstruction returns an instruction as written, on one line, with
// ARG, ENV and LABEL values and credentials masked: the display form the
// fingerprint records.
func maskedInstruction(in *dockerfile.Instruction) string {
	return redact.Credentials(redact.Instruction(in.Kind, strings.TrimSpace(in.Original)))
}

// failedStep returns the lowest mapped step that failed. BuildKit cancels
// the steps running beside it, which are not run, not failed.
func (c *ruleCtx) failedStep() (int, bool) {
	step := 0
	for _, s := range c.in.Mapping.Steps {
		if s.Failed && (step == 0 || s.Step < step) {
			step = s.Step
		}
	}
	return step, step != 0
}
