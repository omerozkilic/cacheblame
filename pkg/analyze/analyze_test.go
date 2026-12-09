package analyze

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	goldenfile "github.com/omerozkilic/cacheblame/internal/testutil/golden"
	"github.com/omerozkilic/cacheblame/internal/testutil/reportschema"
	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/fingerprint"
	"github.com/omerozkilic/cacheblame/pkg/report"
	"github.com/omerozkilic/cacheblame/pkg/store"
	"github.com/omerozkilic/cacheblame/pkg/trace"
)

// designDockerfile is the example of design §6.
const designDockerfile = `ARG GO_VERSION=1.24
FROM golang:${GO_VERSION} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -o /out/app ./cmd/app

FROM gcr.io/distroless/static-debian12 AS runtime
COPY --from=build /out/app /app
ENTRYPOINT ["/app"]
`

// vspec is one hand-built vertex of a test build: the step it maps to, its
// input steps, whether it was cached, its start offset and duration.
type vspec struct {
	step    int
	inputs  []int
	cached  bool
	failed  bool
	notRun  bool
	startMs int64 // -1: no timestamps
	durMs   int64
	method  string // default trace.MethodProvenance
}

var t0 = time.Date(2026, 12, 8, 10, 20, 1, 0, time.UTC)

// designSpecs is the second build of design §6: step 5 (COPY . .) missed,
// step 6 re-ran after it and step 8 (COPY --from=build) re-ran because stage
// build changed. Step 9 (ENTRYPOINT) has no vertex.
func designSpecs() []vspec {
	return []vspec{
		{step: 1, cached: true, startMs: 0, durMs: 10},
		{step: 2, inputs: []int{1}, cached: true, startMs: 10, durMs: 0},
		{step: 3, inputs: []int{2}, cached: true, startMs: 10, durMs: 0},
		{step: 4, inputs: []int{3}, cached: true, startMs: 10, durMs: 0},
		{step: 5, inputs: []int{4}, startMs: 20, durMs: 400},
		{step: 6, inputs: []int{5}, startMs: 420, durMs: 38210},
		{step: 7, cached: true, startMs: 0, durMs: 10},
		{step: 8, inputs: []int{7, 6}, startMs: 38630, durMs: 310},
	}
}

func vdigest(step int) string { return "sha256:v" + strings.Repeat("0", 2) + string(rune('0'+step)) }

// fakeTrace builds a trace and its mapping from specs. The context source
// vertex is an input of every step vertex.
func fakeTrace(specs []vspec) (*trace.BuildTrace, trace.Mapping) {
	tr := &trace.BuildTrace{Source: trace.SourceRawJSON, Vertices: map[string]*trace.Vertex{}}
	m := trace.Mapping{Vertices: map[string][]int{}}
	ctx := "sha256:context"
	tr.Vertices[ctx] = &trace.Vertex{Digest: ctx, Cached: true}
	tr.Order = append(tr.Order, ctx)
	for _, s := range specs {
		d := vdigest(s.step)
		v := &trace.Vertex{Digest: d, Cached: s.cached, Failed: s.failed, Inputs: []string{ctx}}
		for _, in := range s.inputs {
			v.Inputs = append(v.Inputs, vdigest(in))
		}
		st := trace.StepStatus{Step: s.step, Cached: s.cached, Failed: s.failed, NotRun: s.notRun, Method: s.method}
		if st.Method == "" {
			st.Method = trace.MethodProvenance
		}
		if s.startMs >= 0 && !s.notRun {
			start := t0.Add(time.Duration(s.startMs) * time.Millisecond)
			end := start.Add(time.Duration(s.durMs) * time.Millisecond)
			v.Started, v.Completed = &start, &end
			st.StartedAt, st.DurationMs = &start, s.durMs
			if tr.Started == nil || start.Before(*tr.Started) {
				tr.Started = &start
			}
			if tr.Completed == nil || end.After(*tr.Completed) {
				tr.Completed = &end
			}
		}
		tr.Vertices[d] = v
		tr.Order = append(tr.Order, d)
		m.Vertices[d] = []int{s.step}
		m.Steps = append(m.Steps, st)
		if m.Method == "" {
			m.Method = st.Method
		} else if m.Method != st.Method {
			m.Method = trace.MethodMixed
		}
	}
	slices.SortFunc(m.Steps, func(a, b trace.StepStatus) int { return a.Step - b.Step })
	return tr, m
}

func designPlan(t *testing.T) (*dockerfile.File, *dockerfile.Plan) {
	t.Helper()
	f, err := dockerfile.Parse("Dockerfile", []byte(designDockerfile))
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.Plan(dockerfile.BuildOptions{Target: "runtime", BuildArgs: map[string]string{"GO_VERSION": "1.24"}})
	if err != nil {
		t.Fatal(err)
	}
	return f, p
}

// baselineRecord is the baseline of design §6.
func baselineRecord() *fingerprint.Fingerprint {
	return &fingerprint.Fingerprint{
		Kind: fingerprint.Kind, SchemaVersion: fingerprint.SchemaVersion,
		ID:     "20261208T101502Z-6f1c9a2e",
		Source: &report.Source{VCS: "git", Commit: "4e5f6a7b8c9d0e1f2a3b4c5d6e7f8a9b0c1d2e3f", Ref: "refs/heads/feature/login"},
		Build: fingerprint.BuildMeta{
			Ref:         "default/default/0ablz2i261iu7oixxrauvwgra",
			StartedAt:   "2026-12-08T10:13:40Z",
			CompletedAt: "2026-12-08T10:15:02Z",
			Outcome:     "succeeded",
			Builder:     report.Builder{Name: "default", Node: "default", Driver: "docker", BuildKitVersion: "v0.34.2"},
		},
	}
}

// designInput is the analysis input of design §6 with roots and specs.
func designInput(t *testing.T, specs []vspec, roots ...int) Input {
	t.Helper()
	f, p := designPlan(t)
	tr, m := fakeTrace(specs)
	var rs []trace.Root
	for _, r := range roots {
		rs = append(rs, trace.Root{Step: r, Digest: vdigest(r)})
	}
	return Input{
		Command: "build",
		Tool:    report.Tool{Name: "cacheblame", Version: "v0.2.0"},
		Inputs: report.Inputs{Context: ".", Dockerfile: "Dockerfile", IgnoreFile: ".dockerignore",
			Target: "runtime", Platform: "linux/amd64", BuildArgs: []string{"GO_VERSION"}},
		Build: report.Build{
			Ref:          "default/default/rshc4i1wmfblh36fz66p34f6d",
			Builder:      report.Builder{Name: "default", Node: "default", Driver: "docker", BuildKitVersion: "v0.34.2"},
			CacheImports: []report.CacheRef{}, CacheExports: []report.CacheRef{},
			StartedAt: "2026-12-08T10:20:01Z", CompletedAt: "2026-12-08T10:20:43Z",
			Duration: "PT42S", DurationMs: 41870, Fingerprint: "20261208T102001Z-b71e04d2",
		},
		Baseline: store.Selection{Baseline: baselineRecord(), TiedBy: report.TiedBySameBuilder},
		Trace:    tr, Mapping: m, Roots: rs, Plan: p, File: f,
	}
}

// ruleFunc adapts a function to causeRule.
type ruleFunc func(c *ruleCtx, root trace.Root, d StepDiff) []report.Cause

func (f ruleFunc) Explain(c *ruleCtx, root trace.Root, d StepDiff) []report.Cause {
	return f(c, root, d)
}

// oneCausePerRoot explains every root with a CB001 at the root.
var oneCausePerRoot = ruleFunc(func(c *ruleCtx, root trace.Root, _ StepDiff) []report.Cause {
	cause := newCause("CB001", root.Step, c.stepRef(root.Step).Location)
	cause.Confidence = confidence(c, root.Step)
	cause.Summary = "test cause"
	return []report.Cause{cause}
})

// cb101At8 adds a CB101 at step 8 for root 5, as the upstream rule does in
// the design example.
var cb101At8 = ruleFunc(func(c *ruleCtx, root trace.Root, _ StepDiff) []report.Cause {
	if root.Step != 5 {
		return nil
	}
	cause := newCause("CB101", 8, c.stepRef(8).Location)
	cause.Confidence = confidence(c, 8)
	cause.Summary = "test upstream cause"
	return []report.Cause{cause}
})

// withRules replaces the registered rules for one test.
func withRules(t *testing.T, fallback causeRule, rules ...causeRule) {
	t.Helper()
	oldRules, oldFallback := causeRules, fallbackRule
	causeRules, fallbackRule = rules, fallback
	t.Cleanup(func() { causeRules, fallbackRule = oldRules, oldFallback })
}

// run runs the analysis and checks the report against the schema and the Go
// types.
func run(t *testing.T, in Input) *report.Report {
	t.Helper()
	r := Run(in)
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	reportschema.Validate(t, b)
	reportschema.DecodeStrict(t, b)
	return r
}

func golden(t *testing.T, name string, r *report.Report) {
	t.Helper()
	got, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	goldenfile.Assert(t, filepath.Join("testdata", name), append(got, '\n'))
}

func noticeKinds(r *report.Report) []string {
	var out []string
	for _, n := range r.Notices {
		out = append(out, n.Kind)
	}
	return out
}

func TestRunDesignExampleGolden(t *testing.T) {
	withRules(t, nil, oneCausePerRoot, cb101At8)
	r := run(t, designInput(t, designSpecs(), 5))
	golden(t, "design-example.json", r)
}

func TestRunFirstRun(t *testing.T) {
	withRules(t, nil, oneCausePerRoot)
	specs := designSpecs()
	for i := range specs {
		specs[i].cached = specs[i].step == 1 || specs[i].step == 7
	}
	in := designInput(t, specs, 2)
	in.Baseline = store.Selection{}
	in.Lint = []report.Finding{{
		Code: "CB502", Title: "Unpinned base image", Severity: report.SeverityNote, Confidence: report.ConfidencePossible,
		Summary:  "FROM golang:${GO_VERSION} is not pinned by digest; the tag can move to a new image and invalidate the cache",
		Location: report.Location{File: "Dockerfile", Line: 2, EndLine: 2},
		Evidence: json.RawMessage(`{"reference":"golang:${GO_VERSION}","tagKind":"other"}`),
		Fix:      &report.Fix{Kind: "pin-base-image", Description: "Pin the image by digest"},
		Docs:     "https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB502.md",
	}}
	r := run(t, in)

	if r.Baseline == nil || r.Baseline.Kind != report.BaselineNone || r.Baseline.Note == "" {
		t.Errorf("baseline = %+v, want kind none with a note", r.Baseline)
	}
	if len(r.Causes) != 0 || r.Causes == nil {
		t.Errorf("causes = %v, want []", r.Causes)
	}
	if len(r.Findings) != 1 {
		t.Errorf("findings = %v, want the lint finding", r.Findings)
	}
	if !slices.Contains(noticeKinds(r), report.NoticeNoBaseline) {
		t.Errorf("notices = %v, want no-baseline", noticeKinds(r))
	}
	if r.Consequences != nil || r.EstimatedLoss != nil {
		t.Errorf("first run has consequences %+v or loss %+v", r.Consequences, r.EstimatedLoss)
	}
	if r.FirstMiss == nil || r.FirstMiss.Step != 2 {
		t.Errorf("firstMiss = %+v, want step 2", r.FirstMiss)
	}

	// Same top-level shape as the report contract's first-run example.
	want := topLevelKeys(t, mustRead(t, "../report/testdata/build-first-run.json"))
	b, _ := json.Marshal(r)
	if got := topLevelKeys(t, b); !reflect.DeepEqual(got, want) {
		t.Errorf("top-level keys = %v, want %v", got, want)
	}
	golden(t, "first-run.json", r)
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func topLevelKeys(t *testing.T, b []byte) []string {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return slices.Sorted(maps.Keys(m))
}

func TestRunHit(t *testing.T) {
	withRules(t, nil, oneCausePerRoot)
	specs := designSpecs()
	for i := range specs {
		specs[i].cached = true
	}
	r := run(t, designInput(t, specs))
	if r.Status != report.StatusHit {
		t.Errorf("status = %q, want hit", r.Status)
	}
	if r.FirstMiss != nil || r.Consequences != nil || r.EstimatedLoss != nil || len(r.Causes) != 0 {
		t.Errorf("hit report has miss data: %+v", r)
	}
	if r.Trace == nil || r.Trace.Steps != 8 || r.Trace.Cached != 8 || r.Trace.Executed != 0 {
		t.Errorf("trace = %+v, want 8 steps, all cached", r.Trace)
	}
}

func TestFirstMissIsLowestRoot(t *testing.T) {
	withRules(t, nil, oneCausePerRoot)
	specs := designSpecs()
	specs[7].inputs = []int{7} // step 8 misses on its own
	r := run(t, designInput(t, specs, 8, 5))
	if r.FirstMiss == nil || r.FirstMiss.Step != 5 {
		t.Fatalf("firstMiss = %+v, want step 5", r.FirstMiss)
	}
	c := consequence(t, r, 8)
	if c.Because.Kind != report.BecauseIndependentMiss {
		t.Errorf("step 8 because = %+v, want independent-miss", c.Because)
	}
	if got := causeSteps(r); !reflect.DeepEqual(got, []int{5, 8}) {
		t.Errorf("cause steps = %v, want [5 8]", got)
	}
}

func consequence(t *testing.T, r *report.Report, step int) report.Consequence {
	t.Helper()
	if r.Consequences == nil {
		t.Fatalf("no consequences")
	}
	for _, c := range r.Consequences.Steps {
		if c.Step == step {
			return c
		}
	}
	t.Fatalf("no consequence for step %d in %+v", step, r.Consequences)
	return report.Consequence{}
}

func causeSteps(r *report.Report) []int {
	var out []int
	for _, c := range r.Causes {
		out = append(out, c.Step)
	}
	return out
}

func TestConsequencesParentAndUpstream(t *testing.T) {
	withRules(t, nil, oneCausePerRoot, cb101At8)
	r := run(t, designInput(t, designSpecs(), 5))
	c := r.Consequences
	if c == nil {
		t.Fatal("no consequences")
	}
	if !reflect.DeepEqual(c.RerunSteps, []int{6, 8}) {
		t.Errorf("rerunSteps = %v, want [6 8]", c.RerunSteps)
	}
	if !reflect.DeepEqual(c.Stages, []string{"build", "runtime"}) {
		t.Errorf("stages = %v, want [build runtime]", c.Stages)
	}
	if got := consequence(t, r, 6).Because; got != (report.Because{Kind: report.BecauseParentStep, Step: 5}) {
		t.Errorf("step 6 because = %+v", got)
	}
	if got := consequence(t, r, 8).Because; got != (report.Because{Kind: report.BecauseUpstreamStage, Stage: "build", Step: 5, Code: "CB101"}) {
		t.Errorf("step 8 because = %+v", got)
	}
	s8 := consequence(t, r, 8)
	if s8.Instruction != "COPY --from=build /out/app /app" || s8.StageStep != 2 || s8.Of != 9 || s8.DurationMs != 310 ||
		s8.Location != (report.Location{File: "Dockerfile", Line: 10, EndLine: 10}) {
		t.Errorf("step 8 ref = %+v", s8.StepRef)
	}
}

func TestUpstreamWithoutCB101HasNoCode(t *testing.T) {
	withRules(t, nil, oneCausePerRoot)
	r := run(t, designInput(t, designSpecs(), 5))
	if got := consequence(t, r, 8).Because; got != (report.Because{Kind: report.BecauseUpstreamStage, Stage: "build", Step: 5}) {
		t.Errorf("step 8 because = %+v", got)
	}
}

func TestLossSumAndUnion(t *testing.T) {
	withRules(t, nil, oneCausePerRoot)
	specs := designSpecs()
	specs[5].cached = true                                                    // step 6
	specs[4].startMs, specs[4].durMs = 1000, 10000                            // step 5
	specs[7].inputs, specs[7].startMs, specs[7].durMs = []int{7}, 1000, 10000 // step 8, in parallel
	r := run(t, designInput(t, specs, 5, 8))
	l := r.EstimatedLoss
	if l == nil {
		t.Fatal("no estimated loss")
	}
	if l.DurationMs != 20000 || l.WallClockMs != 10000 || l.Duration != "PT20S" || l.WallClock != "PT10S" {
		t.Errorf("loss = %+v, want 20000 ms summed, 10000 ms wall clock", l)
	}
	if !reflect.DeepEqual(l.Steps, []int{5, 8}) || l.Method != report.LossMethodRerunStepDurations || l.Note == "" {
		t.Errorf("loss = %+v", l)
	}
}

func TestLossOmittedWithoutTimestamps(t *testing.T) {
	withRules(t, nil, oneCausePerRoot)
	specs := designSpecs()
	for i := range specs {
		specs[i].startMs = -1
	}
	r := run(t, designInput(t, specs, 5))
	if r.EstimatedLoss != nil {
		t.Errorf("loss = %+v, want none", r.EstimatedLoss)
	}
	if r.Consequences == nil {
		t.Error("consequences missing")
	}
}

func TestTiedProvenanceIsLikely(t *testing.T) {
	withRules(t, nil, oneCausePerRoot)
	r := run(t, designInput(t, designSpecs(), 5))
	if len(r.Causes) != 1 || r.Causes[0].Confidence != report.ConfidenceLikely {
		t.Errorf("causes = %+v, want one likely", r.Causes)
	}
}

func TestUntiedBaselineDowngradesConfidence(t *testing.T) {
	withRules(t, nil, oneCausePerRoot)
	in := designInput(t, designSpecs(), 5)
	in.Baseline.TiedBy = ""
	r := run(t, in)
	if len(r.Causes) != 1 || r.Causes[0].Confidence != report.ConfidencePossible {
		t.Errorf("causes = %+v, want one possible", r.Causes)
	}
	if got := noticeKinds(r); !reflect.DeepEqual(got, []string{report.NoticeBaselineNotTied}) {
		t.Errorf("notices = %v, want one baseline-not-tied", got)
	}

	// The notice SelectBaseline adds is not repeated.
	in.Baseline.Notices = []report.Notice{{Kind: report.NoticeBaselineNotTied, Message: "from the store"}}
	r = run(t, in)
	if got := noticeKinds(r); !reflect.DeepEqual(got, []string{report.NoticeBaselineNotTied}) || r.Notices[0].Message != "from the store" {
		t.Errorf("notices = %+v, want the store's baseline-not-tied only", r.Notices)
	}
	if r.Baseline.TiedBy != "" || r.Baseline.CacheSource != nil {
		t.Errorf("baseline = %+v, want untied", r.Baseline)
	}
}

func TestNameMappedStepIsPossible(t *testing.T) {
	withRules(t, nil, oneCausePerRoot)
	specs := designSpecs()
	specs[4].method = trace.MethodName
	r := run(t, designInput(t, specs, 5))
	if len(r.Causes) != 1 || r.Causes[0].Confidence != report.ConfidencePossible {
		t.Errorf("causes = %+v, want one possible", r.Causes)
	}
}

func TestContextChangedSinceBuild(t *testing.T) {
	withRules(t, nil, oneCausePerRoot)
	in := designInput(t, designSpecs(), 5)
	in.Command = "explain"
	in.ChangedSinceBuild = []string{"cmd/app/main.go"}
	r := run(t, in)
	if !slices.Contains(noticeKinds(r), report.NoticeContextChangedSinceBuild) {
		t.Errorf("notices = %v, want context-changed-since-build", noticeKinds(r))
	}
	if len(r.Causes) != 1 || r.Causes[0].Confidence != report.ConfidencePossible {
		t.Errorf("causes = %+v, want one possible", r.Causes)
	}
}

func TestNoCacheHasNoCauses(t *testing.T) {
	withRules(t, nil, oneCausePerRoot)
	in := designInput(t, designSpecs(), 5)
	in.NoCache = true
	r := run(t, in)
	if len(r.Causes) != 0 || r.Consequences != nil || r.EstimatedLoss != nil {
		t.Errorf("no-cache report has causes %v, consequences %+v, loss %+v", r.Causes, r.Consequences, r.EstimatedLoss)
	}
	if !slices.Contains(noticeKinds(r), report.NoticeCacheDisabled) {
		t.Errorf("notices = %v, want cache-disabled", noticeKinds(r))
	}
}

func TestUnmappedStepsIncomplete(t *testing.T) {
	withRules(t, nil, oneCausePerRoot)
	in := designInput(t, designSpecs(), 5)
	in.Mapping.Unmapped = 2
	r := run(t, in)
	if !slices.Contains(noticeKinds(r), report.NoticeAnalysisIncomplete) {
		t.Errorf("notices = %v, want analysis-incomplete", noticeKinds(r))
	}
}

func TestUnexplainedRootIncomplete(t *testing.T) {
	withRules(t, nil)
	r := run(t, designInput(t, designSpecs(), 5))
	if got := noticeKinds(r); !reflect.DeepEqual(got, []string{report.NoticeAnalysisIncomplete}) {
		t.Errorf("notices = %v, want analysis-incomplete", got)
	}
}

func TestFallbackRuleExplainsTheRest(t *testing.T) {
	onlyFive := ruleFunc(func(c *ruleCtx, root trace.Root, d StepDiff) []report.Cause {
		if root.Step != 5 {
			return nil
		}
		return oneCausePerRoot(c, root, d)
	})
	fallback := ruleFunc(func(c *ruleCtx, root trace.Root, _ StepDiff) []report.Cause {
		cause := newCause("CB900", root.Step, c.stepRef(root.Step).Location)
		cause.Summary = "fallback"
		return []report.Cause{cause}
	})
	withRules(t, fallback, onlyFive)
	specs := designSpecs()
	specs[7].inputs = []int{7}
	r := run(t, designInput(t, specs, 5, 8))
	var codes []string
	for _, c := range r.Causes {
		codes = append(codes, c.Code)
	}
	if !reflect.DeepEqual(codes, []string{"CB001", "CB900"}) || len(r.Notices) != 0 {
		t.Errorf("codes = %v, notices = %v; want CB001 for 5 and CB900 for 8 only", codes, r.Notices)
	}
}

func TestBuildFailedStatus(t *testing.T) {
	withRules(t, nil, oneCausePerRoot)
	specs := designSpecs()
	specs[5].failed = true // step 6
	specs[7].notRun = true // step 8
	r := run(t, designInput(t, specs, 5))
	if r.Status != report.StatusBuildFailed {
		t.Errorf("status = %q, want build-failed", r.Status)
	}
	if r.FirstMiss == nil || r.FirstMiss.Step != 5 {
		t.Errorf("firstMiss = %+v, want 5", r.FirstMiss)
	}
	if r.Trace.Failed != 1 || r.Trace.NotRun != 1 || r.Trace.Executed != 2 {
		t.Errorf("trace = %+v", r.Trace)
	}
	if !reflect.DeepEqual(r.Consequences.RerunSteps, []int{6}) {
		t.Errorf("rerunSteps = %v, want [6]", r.Consequences.RerunSteps)
	}

	// A build that failed outside a mapped step.
	in := designInput(t, designSpecs(), 5)
	in.Failed = true
	if r := run(t, in); r.Status != report.StatusBuildFailed {
		t.Errorf("status = %q, want build-failed", r.Status)
	}
}

func TestStepRefMasksValues(t *testing.T) {
	f, err := dockerfile.Parse("Dockerfile", []byte("FROM alpine AS a\nENV TOKEN=secret-value\nRUN echo hi\n"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.Plan(dockerfile.BuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c := &ruleCtx{in: &Input{Plan: p, File: f, Inputs: report.Inputs{Dockerfile: "Dockerfile"}}}
	if got := c.stepRef(2).Instruction; strings.Contains(got, "secret-value") || !strings.HasPrefix(got, "ENV TOKEN=") {
		t.Errorf("ENV step = %q, want the value masked", got)
	}
	if got := c.stepRef(1); got.Instruction != "FROM alpine AS a" || got.Stage != "a" || got.StageStep != 1 || got.Of != 3 {
		t.Errorf("FROM step = %+v", got)
	}
	if got := maskedInstruction(p.Steps[1].Instr); got != c.stepRef(2).Instruction {
		t.Errorf("maskedInstruction = %q", got)
	}
}

func TestNewCauseUsesRegistry(t *testing.T) {
	c := newCause("CB002", 4, report.Location{File: "Dockerfile", Line: 3, EndLine: 3})
	if c.Code != "CB002" || c.Title != "File metadata changed" || c.Severity != report.SeverityWarning ||
		c.Docs != "https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB002.md" || c.Step != 4 ||
		c.Confidence != report.ConfidencePossible {
		t.Errorf("newCause = %+v", c)
	}
}

// TestRunValidatesAgainstSchema checks every kind of report Run produces
// against the report schema and the Go types (run does both).
func TestRunValidatesAgainstSchema(t *testing.T) {
	withRules(t, nil, oneCausePerRoot, cb101At8)
	variants := map[string]func(*Input){
		"miss":      func(*Input) {},
		"first run": func(in *Input) { in.Baseline = store.Selection{} },
		"untied":    func(in *Input) { in.Baseline.TiedBy = "" },
		"no cache":  func(in *Input) { in.NoCache = true },
		"failed":    func(in *Input) { in.Failed = true },
		"no trace":  func(in *Input) { in.Trace, in.Mapping, in.Roots = nil, trace.Mapping{}, nil },
		"explain": func(in *Input) {
			in.Command, in.Explain, in.ChangedSinceBuild = "explain", true, []string{"go.mod"}
		},
	}
	for name, mutate := range variants {
		t.Run(name, func(t *testing.T) {
			in := designInput(t, designSpecs(), 5)
			mutate(&in)
			run(t, in)
		})
	}
}
