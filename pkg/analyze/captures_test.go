package analyze

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/fingerprint"
	"github.com/omerozkilic/cacheblame/pkg/report"
	"github.com/omerozkilic/cacheblame/pkg/store"
	"github.com/omerozkilic/cacheblame/pkg/trace"
)

// The recorded captures of pkg/trace/testdata (see its README): build 1 is
// the baseline, and b.txt changed before build 2.
const captures = "../trace/testdata"

type captureCase struct {
	name, context string
	opt           dockerfile.BuildOptions
	builder       string

	// Expected analysis of build 2 against build 1.
	firstMiss  int
	rerun      []int
	because    map[int]report.Because
	confidence report.Confidence
}

var captureCases = []captureCase{
	{
		name: "mstage-docker", context: "mstage", builder: "default",
		firstMiss: 7, rerun: []int{8, 11, 12, 13},
		because: map[int]report.Because{
			8:  {Kind: report.BecauseParentStep, Step: 7},
			11: {Kind: report.BecauseUpstreamStage, Stage: "deps", Step: 7},
			12: {Kind: report.BecauseParentStep, Step: 11},
			13: {Kind: report.BecauseParentStep, Step: 12},
		},
		confidence: report.ConfidenceLikely,
	},
	{
		name: "mstage-dc", context: "mstage", builder: "cb-dc",
		firstMiss: 7, rerun: []int{8, 11, 12, 13},
		because: map[int]report.Because{
			8:  {Kind: report.BecauseParentStep, Step: 7},
			11: {Kind: report.BecauseUpstreamStage, Stage: "deps", Step: 7},
		},
		confidence: report.ConfidenceLikely,
	},
	{
		name: "mstage-bk0270", context: "mstage", builder: "cb-old",
		opt:       dockerfile.BuildOptions{NamedContexts: []string{"busybox:1.37"}},
		firstMiss: 7, rerun: []int{8, 11, 12, 13},
		because: map[int]report.Because{
			11: {Kind: report.BecauseUpstreamStage, Stage: "deps", Step: 7},
		},
		confidence: report.ConfidenceLikely,
	},
	{
		name: "nosyntax-docker", context: "nosyntax", builder: "default",
		firstMiss: 12, rerun: []int{13},
		because:    map[int]report.Because{13: {Kind: report.BecauseParentStep, Step: 12}},
		confidence: report.ConfidenceLikely,
	},
	{
		// A gateway frontend: no digestMapping hits, mapped by name.
		name: "syntax110-docker", context: "unnamed", builder: "default",
		firstMiss: 12, rerun: []int{13},
		because:    map[int]report.Because{13: {Kind: report.BecauseParentStep, Step: 12}},
		confidence: report.ConfidencePossible,
	},
	{
		name: "target386-docker", context: "mstage", builder: "default",
		opt:       dockerfile.BuildOptions{Target: "deps", Platform: "linux/386"},
		firstMiss: 3, rerun: []int{4},
		because:    map[int]report.Because{4: {Kind: report.BecauseParentStep, Step: 3}},
		confidence: report.ConfidenceLikely,
	},
}

// withArgs adds the build arg of the captures (README) to opt.
func withArgs(opt dockerfile.BuildOptions) dockerfile.BuildOptions {
	opt.BuildArgs = map[string]string{"CB_ARG": "synthetic-1"}
	return opt
}

// capturedBuild is one recorded build, fingerprinted.
type capturedBuild struct {
	fp      *fingerprint.Fingerprint
	trace   *trace.BuildTrace
	mapping trace.Mapping
	roots   []trace.Root
}

// captureKey is the digest key of the capture tests.
func captureKey(t *testing.T) *fingerprint.Keyer {
	t.Helper()
	k, err := fingerprint.NewKeyer(bytes.Repeat([]byte{7}, fingerprint.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func captureFile(t *testing.T, contextName string, opt dockerfile.BuildOptions) ([]byte, *dockerfile.File, *dockerfile.Plan) {
	t.Helper()
	src := mustRead(t, filepath.Join(captures, "contexts", contextName, "Dockerfile"))
	f, err := dockerfile.Parse("Dockerfile", src)
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.Plan(withArgs(opt))
	if err != nil {
		t.Fatal(err)
	}
	return src, f, p
}

// loadBuild replays build b of case c from its live stream and provenance
// and fingerprints it with the context as recorded, b.txt holding btxt.
func loadBuild(t *testing.T, c captureCase, b, btxt string) capturedBuild {
	t.Helper()
	src, f, plan := captureFile(t, c.context, c.opt)

	dir := t.TempDir()
	ctxDir := filepath.Join(captures, "contexts", c.context)
	entries, err := os.ReadDir(ctxDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data := mustRead(t, filepath.Join(ctxDir, e.Name()))
		if e.Name() == "b.txt" {
			data = []byte(btxt)
		}
		if err := os.WriteFile(filepath.Join(dir, e.Name()), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tbl, _, err := buildcontext.Scan(context.Background(), dir, buildcontext.ScanOptions{})
	if err != nil {
		t.Fatal(err)
	}

	tr, err := trace.ParseStream(bytes.NewReader(mustRead(t, filepath.Join(captures, c.name, b+".rawjson"))), trace.SourceRawJSON)
	if err != nil {
		t.Fatal(err)
	}
	var prov *trace.Provenance
	if pb, err := os.ReadFile(filepath.Join(captures, c.name, b+".provenance.json")); err == nil {
		if prov, err = trace.DecodeProvenance(pb); err != nil {
			t.Fatal(err)
		}
	}
	m := trace.Map(tr, plan, prov)

	opt := withArgs(c.opt)
	fp, err := fingerprint.Build(fingerprint.BuildInput{
		File: f, Plan: plan, Options: opt, Table: tbl, DockerfileBytes: src,
		Keyer: captureKey(t), ID: c.name + "-" + b, Tool: "v0.2.0",
		Build: fingerprint.BuildMeta{
			StartedAt:   tr.Started.UTC().Format(time.RFC3339Nano),
			CompletedAt: tr.Completed.UTC().Format(time.RFC3339Nano),
			Outcome:     "succeeded",
			Builder:     report.Builder{Name: c.builder, Node: c.builder},
		},
		Trace: m.Steps, TraceSource: trace.SourceRawJSON,
	})
	if err != nil {
		t.Fatal(err)
	}
	return capturedBuild{fp: fp, trace: tr, mapping: m, roots: trace.MissRoots(tr, m)}
}

// captureInput is the analysis of build 2 of c against build 1, the
// baseline chosen by the store's selection rules.
func captureInput(t *testing.T, c captureCase) Input {
	t.Helper()
	b1 := loadBuild(t, c, "b1", "b\n")
	b2 := loadBuild(t, c, "b2", "bb\n")
	_, f, plan := captureFile(t, c.context, c.opt)
	first := 0
	if len(b2.roots) > 0 {
		first = b2.roots[0].Step
	}
	sel := store.SelectBaseline([]*fingerprint.Fingerprint{b1.fp}, store.Query{
		StartedAt: *b2.trace.Started, Builder: c.builder, Node: c.builder,
		FirstMissStep: first, KeyID: b2.fp.DigestKey.ID,
	})
	return Input{
		Command: "build", Tool: report.Tool{Name: "cacheblame", Version: "v0.2.0"},
		Inputs:  report.Inputs{Context: ".", Dockerfile: "Dockerfile", Target: c.opt.Target, BuildArgs: []string{"CB_ARG"}},
		Build:   report.Build{Builder: report.Builder{Name: c.builder, Node: c.builder}},
		Current: b2.fp, Baseline: sel,
		Trace: b2.trace, Mapping: b2.mapping, Roots: b2.roots, Plan: plan, File: f,
	}
}

// TestCapturesEndToEnd runs fingerprinting (T19), step diffs (T21), the
// mapping and miss roots (T20) and the analysis together on the recorded
// builds: the single root is the COPY of b.txt, its diff is the content
// change of b.txt, and the steps after it re-ran for the expected reasons.
func TestCapturesEndToEnd(t *testing.T) {
	withRules(t, nil, oneCausePerRoot)
	for _, c := range captureCases {
		t.Run(c.name, func(t *testing.T) {
			in := captureInput(t, c)
			if in.Baseline.Baseline == nil || in.Baseline.TiedBy != report.TiedBySameBuilder {
				t.Fatalf("baseline selection = %+v, want build 1 tied by same builder", in.Baseline)
			}
			if in.Mapping.Unmapped != 0 {
				t.Fatalf("%d unmapped step vertices", in.Mapping.Unmapped)
			}
			if len(in.Roots) != 1 || in.Roots[0].Step != c.firstMiss {
				t.Fatalf("roots = %+v, want step %d", in.Roots, c.firstMiss)
			}

			d := DiffSteps(in.Current, in.Baseline.Baseline)[c.firstMiss]
			want := []fingerprint.PathChange{{Path: "b.txt", Class: fingerprint.ChangeContent}}
			if !d.Comparable || d.Instruction.Changed || len(d.Args) != 0 || d.BaseImage ||
				d.Selection == nil || !reflect.DeepEqual(d.Selection.Changes, want) {
				t.Errorf("root diff = %+v (selection %+v), want only the content change of b.txt", d, d.Selection)
			}
			for n, sd := range DiffSteps(in.Current, in.Baseline.Baseline) {
				if n != c.firstMiss && (sd.Instruction.Changed || len(sd.Args) != 0 || sd.BaseImage ||
					sd.Selection != nil && len(sd.Selection.Changes) != 0) {
					t.Errorf("step %d diff = %+v, want no change", n, sd)
				}
			}

			r := run(t, in)
			if r.Status != report.StatusMiss || r.FirstMiss == nil || r.FirstMiss.Step != c.firstMiss {
				t.Fatalf("status %q, firstMiss %+v; want miss at %d", r.Status, r.FirstMiss, c.firstMiss)
			}
			if !strings.HasPrefix(r.FirstMiss.Instruction, "COPY b.txt") {
				t.Errorf("firstMiss instruction = %q", r.FirstMiss.Instruction)
			}
			if !reflect.DeepEqual(r.Consequences.RerunSteps, c.rerun) {
				t.Errorf("rerunSteps = %v, want %v", r.Consequences.RerunSteps, c.rerun)
			}
			for n, want := range c.because {
				if got := consequence(t, r, n).Because; got != want {
					t.Errorf("step %d because = %+v, want %+v", n, got, want)
				}
			}
			if len(r.Causes) != 1 || r.Causes[0].Confidence != c.confidence {
				t.Errorf("causes = %+v, want one %s", r.Causes, c.confidence)
			}
			if r.EstimatedLoss == nil || r.EstimatedLoss.DurationMs <= 0 || r.EstimatedLoss.WallClockMs > r.EstimatedLoss.DurationMs {
				t.Errorf("loss = %+v", r.EstimatedLoss)
			}
			if r.Trace == nil || r.Trace.Steps != len(in.Mapping.Steps) || r.Trace.Source != report.TraceSourceRawJSON {
				t.Errorf("trace = %+v", r.Trace)
			}
		})
	}
}

// TestCapturesUnchangedRebuildIsHit replays a third build without changes.
func TestCapturesUnchangedRebuildIsHit(t *testing.T) {
	withRules(t, nil, oneCausePerRoot)
	c := captureCases[0]
	in := captureInput(t, c)
	tr, err := trace.ParseStream(bytes.NewReader(mustRead(t, filepath.Join(captures, "nochange-docker", "b3.rawjson"))), trace.SourceRawJSON)
	if err != nil {
		t.Fatal(err)
	}
	in.Trace, in.Mapping = tr, trace.Map(tr, in.Plan, nil)
	in.Roots = trace.MissRoots(tr, in.Mapping)
	r := run(t, in)
	if r.Status != report.StatusHit || r.FirstMiss != nil || len(r.Causes) != 0 || len(r.Notices) != 0 {
		t.Errorf("report = status %q, firstMiss %+v, causes %v, notices %v; want a clean hit", r.Status, r.FirstMiss, r.Causes, r.Notices)
	}
}

// TestCapturesFailedBuild replays a failed first build. The failing step (5,
// RUN exit 3) is not the first miss (4, the COPY before it): the report's
// firstMiss is the root, and the failure is visible only in the trace
// counts.
func TestCapturesFailedBuild(t *testing.T) {
	withRules(t, nil, oneCausePerRoot)
	_, f, plan := captureFile(t, "fail", dockerfile.BuildOptions{})
	tr, err := trace.ParseStream(bytes.NewReader(mustRead(t, filepath.Join(captures, "fail-docker", "b1.rawjson"))), trace.SourceRawJSON)
	if err != nil {
		t.Fatal(err)
	}
	m := trace.Map(tr, plan, nil)
	in := Input{
		Command: "build", Tool: report.Tool{Name: "cacheblame", Version: "v0.2.0"},
		Inputs: report.Inputs{Context: ".", Dockerfile: "Dockerfile"},
		Trace:  tr, Mapping: m, Roots: trace.MissRoots(tr, m), Plan: plan, File: f, Failed: true,
	}
	r := run(t, in)
	if r.Status != report.StatusBuildFailed {
		t.Errorf("status = %q, want build-failed", r.Status)
	}
	if r.FirstMiss == nil || r.FirstMiss.Step != 4 || r.FirstMiss.Instruction != "COPY a.txt /" {
		t.Errorf("firstMiss = %+v, want step 4 (COPY a.txt /)", r.FirstMiss)
	}
	failed := slices.IndexFunc(m.Steps, func(s trace.StepStatus) bool { return s.Failed })
	if failed < 0 || m.Steps[failed].Step != 5 {
		t.Errorf("failed step = %v, want 5", m.Steps)
	}
	if r.FailedStep == nil || r.FailedStep.Step != 5 || !strings.HasPrefix(r.FailedStep.Instruction, "RUN ") {
		t.Errorf("failedStep = %+v, want step 5 (the failing RUN)", r.FailedStep)
	}
	if r.Trace.Failed != 1 || r.Trace.NotRun != 2 {
		t.Errorf("trace = %+v, want 1 failed and 2 not run", r.Trace)
	}
}

// TestEveryRootExplained asserts that the registered rules leave no miss
// root of the recorded builds unexplained.
func TestEveryRootExplained(t *testing.T) {
	if fallbackRule == nil {
		t.Skip("no fallback rule registered yet (CB900)")
	}
	for _, c := range captureCases {
		t.Run(c.name, func(t *testing.T) {
			in := captureInput(t, c)
			r := run(t, in)
			for _, root := range in.Roots {
				if !slices.ContainsFunc(r.Causes, func(cause report.Cause) bool { return cause.Step == root.Step }) {
					t.Errorf("root %d has no cause", root.Step)
				}
			}
			if slices.Contains(noticeKinds(r), report.NoticeAnalysisIncomplete) {
				t.Errorf("notices = %+v, want no analysis-incomplete", r.Notices)
			}
		})
	}
}
