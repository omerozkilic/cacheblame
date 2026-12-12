package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/omerozkilic/cacheblame/internal/testutil/golden"
	"github.com/omerozkilic/cacheblame/internal/testutil/reportschema"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

// The explain fixtures (testdata/explain/<case>/) replay recorded buildx
// history with fakebuildx; see testdata/explain/README.md.

// Records of the mstage-docker case: b1, then b2 after b.txt changed.
const (
	refB1   = "default/default/s9bzj4kiwe6cxd420kr2so5bn"
	refB2   = "default/default/unwwf3ofnu0lhow3ipz5psh1n"
	refFail = "default/default/ptnme9jq903mw91obpe9124o1"
	// The syntax110-docker case (a # syntax= gateway frontend).
	refSyntaxB1 = "default/default/zw2qhsqcor13djdl3qx72efvw"
	refSyntaxB2 = "default/default/vp9pux8zul84fbklx8zglo2ku"
)

var (
	// projectTime is the modification time of the copied project files:
	// before every recorded build.
	projectTime = time.Date(2026, 12, 8, 22, 0, 0, 0, time.UTC)
	b2Started   = time.Date(2026, 12, 8, 22, 41, 19, 965861255, time.UTC)
	b2Completed = time.Date(2026, 12, 8, 22, 41, 20, 253790081, time.UTC)
)

// newExplainEnv is newBuildEnv for an explain case. The project files get
// a modification time before the recorded builds, as if they were edited
// before building.
func newExplainEnv(t *testing.T, caseName string, builds ...string) *buildEnv {
	t.Helper()
	e := newCaseEnv(t, filepath.Join("testdata", "explain", caseName), builds...)
	err := filepath.WalkDir(e.proj, func(p string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(p, projectTime, projectTime)
	})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// explain runs "cacheblame explain args…".
func (e *buildEnv) explain(args ...string) (int, string, string) {
	e.t.Helper()
	var out, errOut bytes.Buffer
	code := runWithDeps(fixedInfo, append([]string{"explain"}, args...), &out, &errOut, e.deps())
	return code, out.String(), errOut.String()
}

// explainJSON runs a JSON explain that must exit with want and returns the
// validated report.
func (e *buildEnv) explainJSON(want int, args ...string) *report.Report {
	e.t.Helper()
	code, out, errOut := e.explain(append([]string{"--format", "json"}, args...)...)
	if code != want {
		e.t.Fatalf("exit = %d, want %d (stderr %q)", code, want, errOut)
	}
	reportschema.Validate(e.t, []byte(out))
	e.checkPrivate(out)
	e.checkPrivate(errOut)
	return reportschema.DecodeStrict(e.t, []byte(out))
}

// edit writes name and sets its modification time to mtime.
func (e *buildEnv) edit(name, content string, mtime time.Time) {
	e.t.Helper()
	e.write(name, content)
	if err := os.Chtimes(filepath.Join(e.proj, name), mtime, mtime); err != nil {
		e.t.Fatal(err)
	}
}

// historyCalls returns the `buildx history` invocations.
func (e *buildEnv) historyCalls() [][]string {
	var out [][]string
	for _, c := range e.runner.Calls() {
		if len(c.Args) > 1 && c.Args[1] == "history" {
			out = append(out, c.Args)
		}
	}
	return out
}

func TestExplainGolden(t *testing.T) {
	for _, format := range []string{"text", "json", "markdown"} {
		t.Run(format, func(t *testing.T) {
			e := newExplainEnv(t, "mstage-docker")
			code, out, errOut := e.explain("--format", format, "--ref", refB1)
			if code != 0 {
				t.Fatalf("explain b1: exit = %d (stderr %q)", code, errOut)
			}
			e.checkPrivate(out)
			if format == "json" {
				reportschema.Validate(t, []byte(out))
				r := reportschema.DecodeStrict(t, []byte(out))
				if r.Command != "explain" || r.Baseline == nil || r.Baseline.Kind != report.BaselineNone || len(r.Findings) == 0 {
					t.Errorf("command %q, baseline %+v, %d findings; want a first run with lint findings", r.Command, r.Baseline, len(r.Findings))
				}
			}
			golden.Assert(t, filepath.Join(e.pkgDir, "testdata", "explain_first_"+format+".golden"), []byte(out))

			// b.txt changed between the two recorded builds.
			e.edit("b.txt", "bb\n", b2Started.Add(-100*time.Millisecond))
			code, out, errOut = e.explain("--format", format, "--ref", refB2)
			if code != 0 {
				t.Fatalf("explain b2: exit = %d (stderr %q)", code, errOut)
			}
			e.checkPrivate(out)
			if format == "json" {
				reportschema.Validate(t, []byte(out))
				r := reportschema.DecodeStrict(t, []byte(out))
				if len(r.Causes) != 2 || r.Causes[0].Code != "CB001" || r.Causes[0].Step != 7 ||
					r.Causes[0].Confidence != report.ConfidenceLikely || r.Causes[1].Code != "CB101" || r.Causes[1].Step != 11 {
					t.Fatalf("causes = %+v, want CB001 at step 7 (likely) and CB101 at step 11", r.Causes)
				}
				if r.Trace == nil || r.Trace.Source != report.TraceSourceHistory {
					t.Errorf("trace = %+v, want source history", r.Trace)
				}
				if r.Build == nil || r.Build.Ref != refB2 || r.Build.Fingerprint == "" {
					t.Errorf("build = %+v", r.Build)
				}
				if hasNotice(r, report.NoticeContextChangedSinceBuild) {
					t.Errorf("notices = %+v: nothing changed after the build", r.Notices)
				}
			}
			if n := len(e.records()); n != 2 {
				t.Errorf("%d records stored, want 2", n)
			}
			golden.Assert(t, filepath.Join(e.pkgDir, "testdata", "explain_second_"+format+".golden"), []byte(out))
		})
	}
}

func TestExplainReusesStoredFingerprint(t *testing.T) {
	e := newExplainEnv(t, "mstage-docker", "b1")
	built := e.runJSON(0, fixtureArgs...)
	e.scans.Store(0)

	r := e.explainJSON(0, "--ref", refB1)
	if r.Build.Fingerprint == "" || r.Build.Fingerprint != built.Build.Fingerprint {
		t.Fatalf("fingerprint = %q, want the stored %q", r.Build.Fingerprint, built.Build.Fingerprint)
	}
	if n := e.scans.Load(); n != 0 {
		t.Errorf("%d context scans, want 0", n)
	}
	if n := len(e.records()); n != 1 {
		t.Errorf("%d records stored, want 1", n)
	}
}

func TestExplainRecordsOnce(t *testing.T) {
	e := newExplainEnv(t, "mstage-docker")
	first := e.explainJSON(0, "--ref", refB1)
	again := e.explainJSON(0, "--ref", refB1)
	if again.Build.Fingerprint != first.Build.Fingerprint || len(e.records()) != 1 || e.scans.Load() != 1 {
		t.Fatalf("fingerprints %q, %q; %d records, %d scans; want the first record reused",
			first.Build.Fingerprint, again.Build.Fingerprint, len(e.records()), e.scans.Load())
	}
}

func TestExplainDefaultRefIsNewestForCwd(t *testing.T) {
	e := newExplainEnv(t, "mstage-docker")
	// The newest record of the history list built another directory.
	r := e.explainJSON(0)
	if r.Build.Ref != refB2 {
		t.Fatalf("ref = %q, want %q", r.Build.Ref, refB2)
	}

	e.runner.Evicted = []string{"unwwf3ofnu0lhow3ipz5psh1n", "s9bzj4kiwe6cxd420kr2so5bn"}
	code, out, errOut := e.explain()
	if code != 1 || out != "" || !strings.Contains(errOut, "--ref") {
		t.Fatalf("no record for the directory: exit = %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestExplainRefForms(t *testing.T) {
	for _, ref := range []string{"unwwf3ofnu0lhow3ipz5psh1n", refB2, "^1"} {
		t.Run(ref, func(t *testing.T) {
			e := newExplainEnv(t, "mstage-docker")
			r := e.explainJSON(0, "--ref", ref)
			if r.Build.Ref != refB2 {
				t.Fatalf("ref = %q, want %q", r.Build.Ref, refB2)
			}
			for _, c := range e.historyCalls() {
				if slices.Contains(c, refB2) {
					t.Fatalf("buildx history called with the full ref: %q", c)
				}
			}
		})
	}
	for _, ref := range []string{"a/b", "^x", "^9", "a/b/c/d", "UPPER"} {
		t.Run("invalid "+ref, func(t *testing.T) {
			e := newExplainEnv(t, "mstage-docker")
			code, out, errOut := e.explain("--ref", ref)
			if code != 1 || out != "" || errOut == "" {
				t.Fatalf("exit = %d, stdout %q, stderr %q", code, out, errOut)
			}
		})
	}
}

func TestExplainContextChangedSinceBuild(t *testing.T) {
	e := newExplainEnv(t, "mstage-docker")
	e.explainJSON(0, "--ref", refB1)
	e.edit("b.txt", "bb\n", b2Completed.Add(time.Minute))
	r := e.explainJSON(0, "--ref", refB2)
	if !strings.Contains(noticeMessage(r, report.NoticeContextChangedSinceBuild), "b.txt") {
		t.Fatalf("notices = %+v, want context-changed-since-build naming b.txt", r.Notices)
	}
	if len(r.Causes) == 0 || r.Causes[0].Code != "CB001" || r.Causes[0].Confidence != report.ConfidencePossible {
		t.Fatalf("causes = %+v, want CB001 possible", r.Causes)
	}
}

func TestExplainEvictedWithoutRecord(t *testing.T) {
	e := newExplainEnv(t, "mstage-docker")
	e.runner.Evicted = []string{"unwwf3ofnu0lhow3ipz5psh1n"}
	code, out, errOut := e.explain("--ref", refB2)
	if code != 1 || out != "" {
		t.Fatalf("exit = %d, stdout %q; want 1 and empty stdout", code, out)
	}
	for _, want := range []string{"50", "48 hours", "cacheblame build"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr = %q, want %q", errOut, want)
		}
	}
	if n := len(e.records()); n != 0 {
		t.Errorf("%d records stored, want 0", n)
	}
}

func TestExplainEvictedWithRecord(t *testing.T) {
	e := newExplainEnv(t, "mstage-docker", "b1", "b2")
	e.runJSON(0, fixtureArgs...)
	e.write("b.txt", "bb\n")
	built := e.runJSON(0, fixtureArgs...)
	e.scans.Store(0)
	e.runner.Evicted = []string{"unwwf3ofnu0lhow3ipz5psh1n"}

	for _, ref := range []string{refB2, "unwwf3ofnu0lhow3ipz5psh1n"} {
		r := e.explainJSON(0, "--ref", ref)
		if r.Build.Ref != refB2 || r.Build.Fingerprint != built.Build.Fingerprint {
			t.Fatalf("build = %+v, want the stored record %q", r.Build, built.Build.Fingerprint)
		}
		if len(r.Causes) == 0 || r.Causes[0].Code != "CB001" || r.Causes[0].Step != 7 ||
			r.Causes[0].Confidence != report.ConfidencePossible {
			t.Fatalf("causes = %+v, want CB001 at step 7, possible", r.Causes)
		}
		if r.FirstMiss == nil || r.FirstMiss.Step != 7 {
			t.Errorf("firstMiss = %+v, want step 7", r.FirstMiss)
		}
		if !strings.Contains(noticeMessage(r, report.NoticeAnalysisIncomplete), "history") {
			t.Errorf("notices = %+v, want an analysis-incomplete notice about the history", r.Notices)
		}
	}
	if n := e.scans.Load(); n != 0 {
		t.Errorf("%d context scans, want 0", n)
	}
	if n := len(e.records()); n != 2 {
		t.Errorf("%d records stored, want 2", n)
	}
}

func TestExplainOldBuildx(t *testing.T) {
	e := newExplainEnv(t, "mstage-docker")
	e.runner.Version = "github.com/docker/buildx v0.20.0 abcdef\n"
	code, out, errOut := e.explain("--ref", refB2)
	if code != 1 || out != "" || !strings.Contains(errOut, "v0.21.0") || !strings.Contains(errOut, "cacheblame build") {
		t.Fatalf("exit = %d, stdout %q, stderr %q", code, out, errOut)
	}
	if n := len(e.historyCalls()); n != 0 {
		t.Fatalf("%d history calls, want 0", n)
	}
}

func TestExplainFailedBuildExits4(t *testing.T) {
	e := newExplainEnv(t, "fail-docker")
	code, out, errOut := e.explain("--format", "json", "--ref", refFail)
	if code != 4 {
		t.Fatalf("exit = %d, want 4 (stderr %q)", code, errOut)
	}
	reportschema.Validate(t, []byte(out))
	r := reportschema.DecodeStrict(t, []byte(out))
	if r.Status != report.StatusBuildFailed || r.FailedStep == nil || r.FailedStep.Step != 5 {
		t.Fatalf("status %q, failedStep %+v; want build-failed at step 5", r.Status, r.FailedStep)
	}
	if !strings.Contains(errOut, "Error: the build failed") {
		t.Errorf("stderr = %q", errOut)
	}
}

func TestExplainGatewayFrontendUsesNames(t *testing.T) {
	e := newExplainEnv(t, "syntax110-docker")
	e.explainJSON(0, "--ref", refSyntaxB1)
	e.edit("b.txt", "bb\n", time.Date(2026, 12, 8, 22, 41, 29, 0, time.UTC))
	r := e.explainJSON(0, "--ref", refSyntaxB2)
	if len(r.Causes) == 0 || r.Causes[0].Code != "CB001" {
		t.Fatalf("causes = %+v, want CB001 first", r.Causes)
	}
	for _, c := range r.Causes {
		if c.Confidence != report.ConfidencePossible {
			t.Errorf("cause %s at step %d is %s, want possible", c.Code, c.Step, c.Confidence)
		}
	}
}

func TestExplainContextArgument(t *testing.T) {
	e := newExplainEnv(t, "mstage-docker")
	sub := filepath.Join(e.proj, "sub")
	if err := os.CopyFS(sub, os.DirFS(filepath.Join(e.runner.Dir, "project"))); err != nil {
		t.Fatal(err)
	}
	r := e.explainJSON(0, "--ref", refB1, "sub")
	if r.Inputs.Context != "sub" || r.Inputs.Dockerfile != "sub/Dockerfile" {
		t.Fatalf("inputs = %+v, want the context and Dockerfile of sub", r.Inputs)
	}
	r = e.explainJSON(0, "--ref", refB1, "-f", "sub/Dockerfile")
	if r.Inputs.Context != "." || r.Inputs.Dockerfile != "sub/Dockerfile" {
		t.Fatalf("inputs = %+v, want the context . and Dockerfile sub/Dockerfile", r.Inputs)
	}
}

func TestExplainHelp(t *testing.T) {
	e := newExplainEnv(t, "mstage-docker")
	code, out, errOut := e.explain("--help")
	if code != 0 || !strings.Contains(out, "--ref") || !strings.Contains(out, "--no-hash-cache") || errOut != "" {
		t.Fatalf("exit = %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestExplainPrice(t *testing.T) {
	e := newExplainEnv(t, "mstage-docker")
	e.explain("--format", "json", "--ref", refB1)
	e.edit("b.txt", "bb\n", b2Started.Add(-100*time.Millisecond))

	code, out, errOut := e.explain("--format", "json", "--price-per-minute", "0.008", "--currency", "EUR", "--ref", refB2)
	if code != 0 {
		t.Fatalf("exit = %d (stderr %q)", code, errOut)
	}
	reportschema.Validate(t, []byte(out))
	r := reportschema.DecodeStrict(t, []byte(out))
	if r.EstimatedLoss == nil || r.EstimatedLoss.Cost == nil {
		t.Fatalf("estimatedLoss = %+v, want a cost", r.EstimatedLoss)
	}
	if c := r.EstimatedLoss.Cost; c.Currency != "EUR" || c.PricePerMinute != 0.008 {
		t.Errorf("cost = %+v", c)
	}

	_, out, _ = e.explain("--format", "json", "--ref", refB2)
	if r := reportschema.DecodeStrict(t, []byte(out)); r.EstimatedLoss == nil || r.EstimatedLoss.Cost != nil {
		t.Errorf("without a price the report has a cost: %+v", r.EstimatedLoss)
	}

	for _, bad := range []string{"-1", "abc", "NaN", "Inf"} {
		code, _, errOut := e.explain("--price-per-minute", bad, "--ref", refB2)
		if code != 1 || !strings.Contains(errOut, "--price-per-minute") {
			t.Errorf("price %q: exit = %d, stderr %q; want exit 1 naming the flag", bad, code, errOut)
		}
	}
}

func TestExplainFailOnMissBeforeStep(t *testing.T) {
	e := newExplainEnv(t, "mstage-docker")
	e.explain("--ref", refB1)
	e.edit("b.txt", "bb\n", b2Started.Add(-100*time.Millisecond))

	// The first miss is at step 7 of 13.
	code, _, errOut := e.explain("--fail-on", "miss-before-step:8", "--ref", refB2)
	if code != 2 || !strings.Contains(errOut, "first cache miss at step 7 is before step 8 (--fail-on miss-before-step:8)") {
		t.Errorf("limit 8: exit = %d, stderr %q; want exit 2 naming the step and the limit", code, errOut)
	}
	if code, _, errOut := e.explain("--fail-on", "miss-before-step:7", "--ref", refB2); code != 0 {
		t.Errorf("limit 7: exit = %d (stderr %q); a miss at step 7 is not before step 7", code, errOut)
	}
}
