package cli

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/omerozkilic/cacheblame/internal/buildxexec"
	"github.com/omerozkilic/cacheblame/internal/testutil/fakebuildx"
	"github.com/omerozkilic/cacheblame/internal/testutil/golden"
	"github.com/omerozkilic/cacheblame/internal/testutil/reportschema"
	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/buildx"
	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/report"
	"github.com/omerozkilic/cacheblame/pkg/trace"
)

// The build fixtures (testdata/build/<case>/) replay recorded buildx output
// with fakebuildx; see testdata/build/README.md.

// fixtureArgs are the buildx arguments of the recorded mstage builds.
var fixtureArgs = []string{"--build-arg", "CB_ARG=synthetic-1", "-o", "type=cacheonly", "."}

// buildEnv is one test project: a copy of a case's project directory as the
// working directory, temporary state and cache directories, and a fake
// buildx replaying the case.
type buildEnv struct {
	t        *testing.T
	pkgDir   string // the package directory: tests run in the project
	proj     string
	state    string
	cache    string
	refs     string
	env      map[string]string
	isTTY    bool
	runner   *fakebuildx.Runner
	runErr   error
	rngState uint64
	scans    atomic.Int32 // context scans started
}

func newBuildEnv(t *testing.T, caseName string, builds ...string) *buildEnv {
	t.Helper()
	return newCaseEnv(t, filepath.Join("testdata", "build", caseName), builds...)
}

// newCaseEnv is newBuildEnv for the case directory caseDir, relative to the
// package directory.
func newCaseEnv(t *testing.T, caseDir string, builds ...string) *buildEnv {
	t.Helper()
	pkgDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	caseDir = filepath.Join(pkgDir, caseDir)
	root := t.TempDir()
	proj := filepath.Join(root, "proj")
	if err := os.CopyFS(proj, os.DirFS(filepath.Join(caseDir, "project"))); err != nil {
		t.Fatal(err)
	}
	t.Chdir(proj)
	e := &buildEnv{
		t:      t,
		pkgDir: pkgDir,
		proj:   proj,
		state:  filepath.Join(root, "state", "cacheblame"),
		cache:  filepath.Join(root, "cache", "hashcache"),
		refs:   filepath.Join(root, "docker", "buildx", "refs"),
		env:    map[string]string{"DOCKER_CONFIG": filepath.Join(root, "docker")},
		runner: fakebuildx.New(caseDir, builds...),
	}
	e.runner.RefsDir = e.refs
	return e
}

func (e *buildEnv) deps() *deps {
	e.rngState++
	return &deps{
		newRunner: func() (buildx.Runner, error) {
			if e.runErr != nil {
				return nil, e.runErr
			}
			return e.runner, nil
		},
		now:      func() time.Time { return time.Date(2026, 12, 8, 22, 0, 0, 0, time.UTC) },
		rand:     rand.NewChaCha8([32]byte{byte(e.rngState)}),
		getenv:   func(k string) string { return e.env[k] },
		goos:     "linux",
		home:     filepath.Dir(e.state),
		stateDir: e.state,
		cacheDir: e.cache,
		isTTY:    e.isTTY,
		git: func(context.Context, string, ...string) ([]byte, error) {
			return nil, errors.New("not a git repository")
		},
		scan: func(ctx context.Context, root string, opt buildcontext.ScanOptions) (*buildcontext.Table, buildcontext.Stats, error) {
			e.scans.Add(1)
			return buildcontext.Scan(ctx, root, opt)
		},
	}
}

// run runs "cacheblame build args…" and returns the exit code and outputs.
func (e *buildEnv) run(args ...string) (int, string, string) {
	e.t.Helper()
	var out, errOut bytes.Buffer
	code := runWithDeps(fixedInfo, append([]string{"build"}, args...), &out, &errOut, e.deps())
	return code, out.String(), errOut.String()
}

// runJSON runs a JSON build that must exit with want and returns the
// validated report.
func (e *buildEnv) runJSON(want int, args ...string) *report.Report {
	e.t.Helper()
	code, out, errOut := e.run(append([]string{"--format", "json"}, args...)...)
	if code != want {
		e.t.Fatalf("exit = %d, want %d (stderr %q)", code, want, errOut)
	}
	reportschema.Validate(e.t, []byte(out))
	e.checkPrivate(out)
	return reportschema.DecodeStrict(e.t, []byte(out))
}

// checkPrivate fails when s holds a build-arg value, an ARG default or an
// absolute path of the test.
func (e *buildEnv) checkPrivate(s string) {
	e.t.Helper()
	for _, bad := range []string{"synthetic-1", "synthetic-default", e.proj, filepath.Dir(e.state)} {
		if strings.Contains(s, bad) {
			e.t.Fatalf("output contains %q:\n%s", bad, s)
		}
	}
}

// records lists the stored record files.
func (e *buildEnv) records() []string {
	e.t.Helper()
	var out []string
	_ = filepath.WalkDir(e.state, func(p string, _ fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(p, ".json.gz") {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func (e *buildEnv) write(name, content string) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.proj, name), []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func hasNotice(r *report.Report, kind string) bool {
	return slices.ContainsFunc(r.Notices, func(n report.Notice) bool { return n.Kind == kind })
}

func noticeMessage(r *report.Report, kind string) string {
	for _, n := range r.Notices {
		if n.Kind == kind {
			return n.Message
		}
	}
	return ""
}

func containsSeq(args, seq []string) bool {
	for i := 0; i+len(seq) <= len(args); i++ {
		if slices.Equal(args[i:i+len(seq)], seq) {
			return true
		}
	}
	return false
}

func TestBuildSplitsFlags(t *testing.T) {
	t.Run("own flags first", func(t *testing.T) {
		e := newBuildEnv(t, "mstage-docker", "b1")
		e.runJSON(0, append([]string{"-t", "x"}, fixtureArgs...)...)
		argv := e.runner.BuildCalls()[0]
		if slices.Contains(argv, "--format") || !containsSeq(argv, []string{"-t", "x"}) {
			t.Fatalf("buildx argv = %q", argv)
		}
	})
	t.Run("double dash ends own flags", func(t *testing.T) {
		e := newBuildEnv(t, "mstage-docker", "b1")
		code, _, errOut := e.run(append([]string{"--fail-on", "any", "--", "--format=x"}, fixtureArgs...)...)
		if code != 2 { // a first run reports lint findings, which violate "any"
			t.Fatalf("exit = %d, want 2 (stderr %q)", code, errOut)
		}
		if argv := e.runner.BuildCalls()[0]; !slices.Contains(argv, "--format=x") {
			t.Fatalf("buildx argv = %q, want --format=x passed through", argv)
		}
	})
	t.Run("after a buildx argument", func(t *testing.T) {
		e := newBuildEnv(t, "mstage-docker", "b1")
		code, out, errOut := e.run(append([]string{"-t", "x", "--format=json"}, fixtureArgs...)...)
		if code != 0 {
			t.Fatalf("exit = %d (stderr %q)", code, errOut)
		}
		if argv := e.runner.BuildCalls()[0]; !slices.Contains(argv, "--format=json") {
			t.Fatalf("buildx argv = %q, want --format=json passed through", argv)
		}
		if strings.HasPrefix(out, "{") {
			t.Fatalf("stdout is JSON, want the text report: %q", out)
		}
	})
}

func TestBuildArgvAndEnv(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1")
	e.runJSON(0, append([]string{"--progress", "plain", "--metadata-file", "m.json"}, fixtureArgs...)...)
	var call fakebuildx.Call
	for _, c := range e.runner.Calls() {
		if len(c.Args) > 1 && c.Args[1] == "build" {
			call = c
		}
	}
	if call.Args[2] != "--progress=rawjson" || call.Args[3] != "--metadata-file" || call.Args[4] == "m.json" {
		t.Fatalf("buildx argv = %q", call.Args)
	}
	if slices.Contains(call.Args, "plain") {
		t.Fatalf("buildx argv keeps the user's --progress: %q", call.Args)
	}
	if !slices.Contains(call.Env, "BUILDX_METADATA_PROVENANCE=disabled") {
		t.Fatalf("env = %q", call.Env)
	}
}

func TestBuildFirstRunGolden(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		t.Run(format, func(t *testing.T) {
			e := newBuildEnv(t, "mstage-docker", "b1")
			code, out, errOut := e.run(append([]string{"--format", format}, fixtureArgs...)...)
			if code != 0 {
				t.Fatalf("exit = %d (stderr %q)", code, errOut)
			}
			e.checkPrivate(out)
			if format == "json" {
				reportschema.Validate(t, []byte(out))
				r := reportschema.DecodeStrict(t, []byte(out))
				if r.Baseline == nil || r.Baseline.Kind != report.BaselineNone || !hasNotice(r, report.NoticeNoBaseline) {
					t.Errorf("baseline = %+v, notices %+v; want a first run", r.Baseline, r.Notices)
				}
				if len(r.Findings) == 0 {
					t.Error("a first run reports the lint findings; got none")
				}
				if r.Build == nil || r.Build.Fingerprint == "" || r.Build.Ref != "default/default/s9bzj4kiwe6cxd420kr2so5bn" {
					t.Errorf("build = %+v", r.Build)
				}
			}
			if n := len(e.records()); n != 1 {
				t.Errorf("%d records stored, want 1", n)
			}
			golden.Assert(t, filepath.Join(e.pkgDir, "testdata", "build_first_"+format+".golden"), []byte(out))
		})
	}
}

// secondRun builds b1, edits b.txt and builds b2, as recorded.
func secondRun(t *testing.T, e *buildEnv, args ...string) (int, string, string) {
	t.Helper()
	if code, _, errOut := e.run(fixtureArgs...); code != 0 {
		t.Fatalf("first build: exit = %d (stderr %q)", code, errOut)
	}
	e.write("b.txt", "bb\n")
	return e.run(append(args, fixtureArgs...)...)
}

func TestBuildSecondRunGolden(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		t.Run(format, func(t *testing.T) {
			e := newBuildEnv(t, "mstage-docker", "b1", "b2")
			code, out, errOut := secondRun(t, e, "--format", format)
			if code != 0 {
				t.Fatalf("exit = %d (stderr %q)", code, errOut)
			}
			e.checkPrivate(out)
			if format == "json" {
				reportschema.Validate(t, []byte(out))
				r := reportschema.DecodeStrict(t, []byte(out))
				// b.txt changed: CB001 at its COPY, and CB101 at the COPY
				// --from=deps of b.out, which the RUN in deps rewrote.
				if len(r.Causes) != 2 || r.Causes[0].Code != "CB001" || r.Causes[0].Step != 7 ||
					r.Causes[0].Confidence != report.ConfidenceLikely || r.Causes[1].Code != "CB101" || r.Causes[1].Step != 11 {
					t.Fatalf("causes = %+v, want CB001 at step 7 (likely) and CB101 at step 11", r.Causes)
				}
				if r.Baseline == nil || r.Baseline.TiedBy != report.TiedBySameBuilder {
					t.Errorf("baseline = %+v", r.Baseline)
				}
				if len(r.Findings) != 0 {
					t.Errorf("findings = %+v, want none after the first run", r.Findings)
				}
			}
			if n := len(e.records()); n != 2 {
				t.Errorf("%d records stored, want 2", n)
			}
			golden.Assert(t, filepath.Join(e.pkgDir, "testdata", "build_second_"+format+".golden"), []byte(out))
		})
	}
}

func TestBuildHit(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b3")
	r := e.runJSON(0, fixtureArgs...)
	if r.Status != report.StatusHit || r.FirstMiss != nil {
		t.Fatalf("status %q, firstMiss %+v; want a hit", r.Status, r.FirstMiss)
	}
}

func TestBuildFailedExits4(t *testing.T) {
	e := newBuildEnv(t, "fail-docker", "b1")
	code, out, errOut := e.run("--format", "json", "-o", "type=cacheonly", ".")
	if code != 4 {
		t.Fatalf("exit = %d, want 4 (stderr %q)", code, errOut)
	}
	reportschema.Validate(t, []byte(out))
	r := reportschema.DecodeStrict(t, []byte(out))
	if r.Status != report.StatusBuildFailed || r.FailedStep == nil || r.FailedStep.Step != 5 {
		t.Fatalf("status %q, failedStep %+v; want build-failed at step 5", r.Status, r.FailedStep)
	}
	// The ref comes from buildx's local state: a failed build writes no
	// metadata file.
	if r.Build == nil || r.Build.Ref != "default/default/ptnme9jq903mw91obpe9124o1" {
		t.Errorf("build = %+v", r.Build)
	}
	if !strings.Contains(errOut, "Error: the build failed") {
		t.Errorf("stderr = %q, want an error line", errOut)
	}
	if n := len(e.records()); n != 1 {
		t.Errorf("%d records stored, want 1 (failed builds are recorded)", n)
	}
}

func TestBuildFailsBeforeVertexExits1(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1")
	e.runner.NoVertex = true
	code125 := 125
	e.runner.ExitCode = &code125
	code, out, errOut := e.run(fixtureArgs...)
	if code != 1 || out != "" {
		t.Fatalf("exit = %d, stdout %q; want 1 and empty stdout", code, out)
	}
	if !strings.Contains(errOut, "ERROR: failed to build") || !strings.Contains(errOut, "Error: docker buildx build failed before the build started (exit status 125)") {
		t.Fatalf("stderr = %q", errOut)
	}
	if n := len(e.records()); n != 0 {
		t.Errorf("%d records stored, want 0", n)
	}
}

func TestBuildOldBuildx(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1")
	e.runner.Version = "github.com/docker/buildx v0.12.1 abcdef\n"
	code, out, errOut := e.run(fixtureArgs...)
	if code != 1 || out != "" || !strings.Contains(errOut, "v0.13.0") {
		t.Fatalf("exit = %d, stdout %q, stderr %q", code, out, errOut)
	}
	if len(e.runner.BuildCalls()) != 0 {
		t.Fatal("the build ran")
	}
}

func TestBuildMissingDocker(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1")
	e.runErr = buildxexec.ErrDockerNotFound
	code, out, errOut := e.run(fixtureArgs...)
	if code != 1 || out != "" || !strings.Contains(errOut, "docker not found") {
		t.Fatalf("exit = %d, stdout %q, stderr %q", code, out, errOut)
	}

	e.runErr = nil
	e.runner.VersionErr = errors.New("exit status 1")
	code, _, errOut = e.run(fixtureArgs...)
	if code != 1 || !strings.Contains(errOut, "buildx") {
		t.Fatalf("missing buildx: exit = %d, stderr %q", code, errOut)
	}
}

func TestBuildDaemonUnreachable(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1")
	e.runner.InspectOut = "Name:   default\nDriver: \nError:  Cannot connect to the Docker daemon\n"
	code, out, errOut := e.run(fixtureArgs...)
	if code != 1 || out != "" || !strings.Contains(errOut, "cannot reach the Docker daemon") {
		t.Fatalf("exit = %d, stdout %q, stderr %q", code, out, errOut)
	}
	if len(e.runner.BuildCalls()) != 0 {
		t.Fatal("the build ran")
	}
}

func TestBuildRejectsCallCheckPrint(t *testing.T) {
	for _, flag := range []string{"--call=check", "--check", "--print=outline"} {
		t.Run(flag, func(t *testing.T) {
			e := newBuildEnv(t, "mstage-docker", "b1")
			code, out, errOut := e.run(flag, ".")
			if code != 1 || out != "" || !strings.Contains(errOut, "not supported") {
				t.Fatalf("exit = %d, stdout %q, stderr %q", code, out, errOut)
			}
			if n := len(e.runner.Calls()); n != 0 {
				t.Fatalf("docker was run %d times", n)
			}
		})
	}
}

func TestBuildStdoutPassthroughSendsReportToStderr(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1")
	e.runner.Stdout = []byte("tar\x00bytes\n")
	code, out, errOut := e.run("--build-arg", "CB_ARG=synthetic-1", "-o", "-", ".")
	if code != 0 {
		t.Fatalf("exit = %d (stderr %q)", code, errOut)
	}
	if out != "tar\x00bytes\n" {
		t.Fatalf("stdout = %q, want buildx's bytes only", out)
	}
	if !strings.Contains(errOut, "no baseline yet") {
		t.Fatalf("stderr = %q, want the text report", errOut)
	}
}

func TestBuildRejectsJSONWhenBuildxUsesStdout(t *testing.T) {
	for _, args := range [][]string{{"-o", "-", "."}, {"-q", "."}, {"--output", "type=tar", "."}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			e := newBuildEnv(t, "mstage-docker", "b1")
			code, out, errOut := e.run(append([]string{"--format", "json"}, args...)...)
			if code != 1 || out != "" || !strings.Contains(errOut, "--format json") {
				t.Fatalf("exit = %d, stdout %q, stderr %q", code, out, errOut)
			}
			if n := len(e.runner.Calls()); n != 0 {
				t.Fatalf("docker was run %d times", n)
			}
		})
	}
}

func TestBuildQuietEmulated(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1")
	e.runner.ExtraMeta = map[string]string{
		"containerimage.digest":        "sha256:1111111111111111111111111111111111111111111111111111111111111111",
		"containerimage.config.digest": "sha256:2222222222222222222222222222222222222222222222222222222222222222",
	}
	code, out, errOut := e.run("-q", "--build-arg", "CB_ARG=synthetic-1", ".")
	if code != 0 {
		t.Fatalf("exit = %d (stderr %q)", code, errOut)
	}
	if out != "sha256:2222222222222222222222222222222222222222222222222222222222222222\n" {
		t.Fatalf("stdout = %q, want the image id only", out)
	}
	if !strings.Contains(errOut, "no baseline yet") || strings.Contains(errOut, "#1 ") {
		t.Fatalf("stderr = %q, want the report and no progress", errOut)
	}
	if argv := e.runner.BuildCalls()[0]; slices.Contains(argv, "-q") {
		t.Fatalf("buildx argv = %q, want -q removed", argv)
	}
}

func TestBuildUnsupportedContext(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1")
	r := e.runJSON(0, "--build-arg", "CB_ARG=synthetic-1", "https://example.com/app.tar.gz")
	if !hasNotice(r, report.NoticeUnsupportedContext) || len(r.Causes) != 0 || len(r.Findings) != 0 {
		t.Fatalf("notices %+v, causes %+v, findings %d", r.Notices, r.Causes, len(r.Findings))
	}
	if len(e.runner.BuildCalls()) != 1 {
		t.Fatal("the build did not run")
	}
	if n := len(e.records()); n != 0 {
		t.Errorf("%d records stored, want 0", n)
	}
}

func TestBuildMultiPlatformNotAnalysed(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1")
	r := e.runJSON(0, append([]string{"--platform", "linux/amd64,linux/arm64"}, fixtureArgs...)...)
	if !strings.Contains(noticeMessage(r, report.NoticeUnsupportedContext), "platform") || len(r.Causes) != 0 {
		t.Fatalf("notices %+v, causes %+v", r.Notices, r.Causes)
	}
}

func TestBuildNoCacheNotice(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1", "b2")
	code, out, errOut := secondRun(t, e, "--format", "json", "--no-cache")
	if code != 0 {
		t.Fatalf("exit = %d (stderr %q)", code, errOut)
	}
	r := reportschema.DecodeStrict(t, []byte(out))
	if !hasNotice(r, report.NoticeCacheDisabled) || len(r.Causes) != 0 {
		t.Fatalf("notices %+v, causes %+v", r.Notices, r.Causes)
	}
}

func TestBuildHistoryUnavailableUsesNames(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1", "b2")
	e.runner.NoHistory = true
	code, out, errOut := secondRun(t, e, "--format", "json")
	if code != 0 {
		t.Fatalf("exit = %d (stderr %q)", code, errOut)
	}
	r := reportschema.DecodeStrict(t, []byte(out))
	// Steps mapped by name cap the confidence at possible.
	if len(r.Causes) == 0 || r.Causes[0].Code != "CB001" || r.Causes[0].Step != 7 ||
		r.Causes[0].Confidence != report.ConfidencePossible {
		t.Fatalf("causes = %+v, want CB001 at step 7, possible", r.Causes)
	}
	if hasNotice(r, report.NoticeAnalysisIncomplete) {
		t.Errorf("notices = %+v: every step maps by name", r.Notices)
	}
}

func TestBuildStoreNone(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1", "b2")
	code, out, errOut := secondRun(t, e, "--format", "json", "--store", "none")
	if code != 0 {
		t.Fatalf("exit = %d (stderr %q)", code, errOut)
	}
	r := reportschema.DecodeStrict(t, []byte(out))
	if r.Baseline == nil || r.Baseline.Kind != report.BaselineNone {
		t.Fatalf("baseline = %+v, want none", r.Baseline)
	}
	_ = os.RemoveAll(e.state) // the first build stored a record
	e.write("b.txt", "b\n")
	e.runner = fakebuildx.New(e.runner.Dir, "b1", "b2")
	for range 2 {
		r := e.runJSON(0, append([]string{"--store", "none"}, fixtureArgs...)...)
		msg := noticeMessage(r, report.NoticeNoBaseline)
		if r.Baseline.Kind != report.BaselineNone || msg == "" || strings.Contains(msg, "was recorded") ||
			strings.Contains(r.Baseline.Note, "will be compared") || r.Build.Fingerprint != "" {
			t.Fatalf("baseline %+v, no-baseline notice %q, build %+v", r.Baseline, msg, r.Build)
		}
	}
	if _, err := os.Stat(e.state); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("state directory exists (%v): --store none writes nothing", err)
	}
}

func TestBuildStoreFromEnvironment(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1")
	e.env["CACHEBLAME_STORE"] = "records"
	e.runJSON(0, fixtureArgs...)
	if _, err := os.Stat(filepath.Join(e.proj, "records", "store.json")); err != nil {
		t.Fatalf("store from CACHEBLAME_STORE: %v", err)
	}
}

func TestBuildStoreUnwritable(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1")
	e.write("not-a-dir", "x")
	r := e.runJSON(0, append([]string{"--store", "not-a-dir"}, fixtureArgs...)...)
	if !hasNotice(r, report.NoticeAnalysisIncomplete) || r.Build.Fingerprint != "" {
		t.Fatalf("notices %+v, build %+v; want analysis-incomplete and no fingerprint id", r.Notices, r.Build)
	}
}

func TestBuildBadStoreScheme(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1")
	code, out, errOut := e.run(append([]string{"--store", "oci://x"}, fixtureArgs...)...)
	if code != 1 || out != "" || !strings.Contains(errOut, "v0.6") || len(e.runner.Calls()) != 0 {
		t.Fatalf("exit = %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestBuildFailOn(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1", "b2")
	code, out, errOut := secondRun(t, e, "--fail-on", "code:CB001")
	if code != 2 || !strings.Contains(out, "CB001") {
		t.Fatalf("exit = %d (stdout %q)", code, out)
	}
	if !strings.Contains(errOut, "Error: 1 cause violates --fail-on") {
		t.Fatalf("stderr = %q", errOut)
	}
}

func TestBuildInterrupted(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1")
	e.runner.StreamErr = &buildxexec.InterruptError{Signal: os.Interrupt}
	code, out, _ := e.run(fixtureArgs...)
	if code != 130 || out != "" {
		t.Fatalf("exit = %d, stdout %q; want 130 and empty stdout", code, out)
	}
	if n := len(e.records()); n != 0 {
		t.Errorf("%d records stored, want 0", n)
	}
}

func TestBuildMetadataFileCopied(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1")
	e.runJSON(0, append([]string{"--metadata-file", "meta-out.json"}, fixtureArgs...)...)
	b, err := os.ReadFile(filepath.Join(e.proj, "meta-out.json"))
	if err != nil || !strings.Contains(string(b), "default/default/s9bzj4kiwe6cxd420kr2so5bn") {
		t.Fatalf("metadata file = %q, %v", b, err)
	}
}

func TestBuildRedactAuto(t *testing.T) {
	cases := []struct {
		name   string
		ci     string
		isTTY  bool
		masked bool
	}{
		{"CI", "true", true, true},
		{"not a terminal", "", false, true},
		{"terminal", "", true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newBuildEnv(t, "mstage-docker", "b1")
			e.env["CI"] = c.ci
			e.isTTY = c.isTTY
			code, _, errOut := e.run(fixtureArgs...)
			if code != 0 {
				t.Fatalf("exit = %d (stderr %q)", code, errOut)
			}
			if !strings.Contains(errOut, "#1 ") {
				t.Fatalf("stderr = %q, want progress", errOut)
			}
			if got := !strings.Contains(errOut, "synthetic-1"); got != c.masked {
				t.Fatalf("masked = %t, want %t:\n%s", got, c.masked, errOut)
			}
		})
	}
}

func TestBuildHashCache(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1", "b2")
	e.runJSON(0, append([]string{"--no-hash-cache"}, fixtureArgs...)...)
	if _, err := os.Stat(e.cache); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("hash cache written with --no-hash-cache (%v)", err)
	}
	e.runJSON(0, fixtureArgs...)
	entries, err := os.ReadDir(e.cache)
	if err != nil || len(entries) != 1 {
		t.Fatalf("hash cache = %v, %v; want one file", entries, err)
	}
}

func TestBuildHelp(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker")
	code, out, errOut := e.run("--help")
	if code != 0 || !strings.Contains(out, "--no-hash-cache") || errOut != "" {
		t.Fatalf("exit = %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestMaskValuesIncludeDefaults(t *testing.T) {
	src := "ARG META=meta-default-value\nARG UNUSED\nFROM busybox:${META}\nARG CB_ARG=synthetic-default\nARG TARGETARCH\nENV PLAIN=not-an-arg\nRUN echo $CB_ARG\n"
	f, err := dockerfile.Parse("Dockerfile", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	got := maskValues(f, dockerfile.BuildOptions{Platform: "linux/amd64", BuildArgs: map[string]string{"CB_ARG": "synthetic-1"}})
	for _, want := range []string{"synthetic-1", "synthetic-default", "meta-default-value"} {
		if !slices.Contains(got, want) {
			t.Errorf("mask values lack %q", want)
		}
	}
	for _, unwanted := range []string{"not-an-arg", "amd64"} {
		if slices.Contains(got, unwanted) {
			t.Errorf("mask values contain %q", unwanted)
		}
	}
}

func TestArgOrigins(t *testing.T) {
	env := map[string]string{"FROM_ENV": "env-value", "SOURCE_DATE_EPOCH": "1"}
	inv, err := buildx.ParseArgs([]string{"--build-arg", "FROM_CLI=x", "--build-arg", "FROM_ENV", "--build-arg", "EMPTY=", "."},
		func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	got := (&buildRun{inv: inv}).argOrigins()
	want := map[string]string{"FROM_ENV": "env", "SOURCE_DATE_EPOCH": "env"}
	if !maps.Equal(got, want) {
		t.Fatalf("argOrigins = %v, want %v", got, want)
	}
}

func TestBaseDigests(t *testing.T) {
	f, err := dockerfile.Parse("Dockerfile", []byte("FROM busybox AS a\nFROM docker.io/library/alpine:3.20 AS b\nFROM a\nFROM ghcr.io/x/y:1\n"))
	if err != nil {
		t.Fatal(err)
	}
	prov := &trace.Provenance{Materials: map[string]string{
		"busybox:latest": "sha256:aa", "alpine:3.20": "sha256:bb", "ghcr.io/x/y:2": "sha256:cc",
	}}
	got := baseDigests(f, prov)
	want := map[int]string{0: "sha256:aa", 1: "sha256:bb"}
	if !maps.Equal(got, want) {
		t.Fatalf("baseDigests = %v, want %v", got, want)
	}
}
