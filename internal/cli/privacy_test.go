package cli

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/omerozkilic/cacheblame/internal/testutil/fakebuildx"
	"github.com/omerozkilic/cacheblame/internal/testutil/reportschema"
	"github.com/omerozkilic/cacheblame/pkg/buildx"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

// The privacy sentinels: build-arg values (synthetic-1 from the command
// line, the others Dockerfile defaults, ENV and LABEL values of
// testdata/privacy/Dockerfile) and the credentials of a --cache-to spec.
// None may be printed (except buildx's own output with --redact off) or
// stored.
const (
	sentinelAccessKey = "AKIAQSENTINEL0000000"
	sentinelSecretKey = "SentinelSecretKey0000"
)

var privacySentinels = []string{
	"synthetic-1", "synthetic-default", "c0ffee-sentinel", "9.9.9-sentinel",
	sentinelAccessKey, sentinelSecretKey,
}

// s3CacheTo is a --cache-to spec with credentials, a region and a bucket,
// none of which may be shown.
var s3CacheTo = "type=s3,region=eu-sentinel-1,bucket=bucket-sentinel,access_key_id=" + sentinelAccessKey +
	",secret_access_key=" + sentinelSecretKey

// Digests of the vertices whose logs the privacy tests extend: the final
// RUN of mstage-docker b1 and the failing RUN of fail-docker b1.
const (
	mstageRunVertex = "sha256:85bc1224732a790f5709e9d38d3aedbdcf0096b4187951fdf2d0c0b7c004f060"
	failRunVertex   = "sha256:022039780dfb6ffbfea20fad9f5ae33640030beaf352f2864b6049f591e8a2ed"
)

// newPrivacyEnv is newBuildEnv for caseName with the project's Dockerfile
// replaced by testdata/privacy/Dockerfile, the recorded one with sentinel
// defaults, ENV and LABEL values. Its steps are those of the recorded
// Dockerfile, so the recorded vertices map to them by name.
func newPrivacyEnv(t *testing.T, newEnv func(*testing.T, string, ...string) *buildEnv, caseName string, builds ...string) *buildEnv {
	t.Helper()
	e := newEnv(t, caseName, builds...)
	src, err := os.ReadFile(filepath.Join(e.pkgDir, "testdata", "privacy", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	e.write("Dockerfile", string(src))
	// The recorded provenance locates steps by line, which the sentinel
	// lines move: map by vertex name.
	e.runner.NoHistory = true
	return e
}

// leaks returns the sentinels and absolute test paths s contains.
func (e *buildEnv) leaks(s string) []string {
	root := filepath.Dir(filepath.Dir(e.state))
	var out []string
	for _, bad := range append(slices.Clone(privacySentinels), "eu-sentinel-1", "bucket-sentinel",
		root, filepath.ToSlash(root), e.proj, filepath.ToSlash(e.proj)) {
		if strings.Contains(s, bad) {
			out = append(out, bad)
		}
	}
	return out
}

// noLeak fails when s, named what, holds a sentinel or an absolute path.
func (e *buildEnv) noLeak(what, s string) {
	e.t.Helper()
	if l := e.leaks(s); len(l) > 0 {
		e.t.Errorf("%s contains %q:\n%s", what, l, s)
	}
}

// progressLine matches the lines of the re-rendered progress: what buildx
// reported, which --redact off shows as it is. Every other stderr line is
// cacheblame's own.
var progressLine = regexp.MustCompile(`^#\d+ `)

// ownLines returns the stderr lines that are not re-rendered progress.
func ownLines(stderr string) string {
	var out []string
	for l := range strings.Lines(stderr) {
		if !progressLine.MatchString(l) {
			out = append(out, l)
		}
	}
	return strings.Join(out, "")
}

// injectRunner replays a case and adds a log line to vertex after its first
// recorded log line, as if the step printed text.
type injectRunner struct {
	*fakebuildx.Runner
	vertex string
	text   string
}

func (r injectRunner) Stream(ctx context.Context, args, env []string, stdout io.Writer, stderrLine func([]byte)) (int, error) {
	marker := []byte(`{"logs":[{"vertex":"` + r.vertex + `"`)
	done := false
	return r.Runner.Stream(ctx, args, env, stdout, func(line []byte) {
		stderrLine(line)
		if !done && bytes.HasPrefix(line, marker) {
			done = true
			stderrLine(fmt.Appendf(nil, `{"logs":[{"vertex":%q,"stream":1,"data":%q}]}`,
				r.vertex, base64.StdEncoding.EncodeToString([]byte(r.text+"\n"))))
		}
	})
}

// inject makes e's builds print text in the logs of vertex.
func (e *buildEnv) inject(vertex, text string) *deps {
	d := e.deps()
	d.newRunner = func() (buildx.Runner, error) { return injectRunner{e.runner, vertex, text}, nil }
	return d
}

func (e *buildEnv) runDeps(d *deps, command string, args ...string) (int, string, string) {
	e.t.Helper()
	var out, errOut bytes.Buffer
	code := runWithDeps(fixedInfo, append([]string{command}, args...), &out, &errOut, d)
	return code, out.String(), errOut.String()
}

// checkStreams checks the outputs of a build or explain run with --redact
// mode and CI set: stdout and cacheblame's own stderr lines never hold a
// sentinel, and the whole stderr holds none unless --redact is off.
func (e *buildEnv) checkStreams(mode, stdout, stderr string) {
	e.t.Helper()
	e.noLeak("stdout", stdout)
	e.noLeak("cacheblame's own stderr lines", ownLines(stderr))
	if mode != "off" { // auto masks: CI is set
		e.noLeak("stderr", stderr)
	}
}

var redactModesUnderTest = []string{"on", "off", "auto"}

func TestBuildNeverPrintsArgValues(t *testing.T) {
	const printed = "step output synthetic-1 9.9.9-sentinel synthetic-default"
	for _, format := range buildFormats {
		for _, mode := range redactModesUnderTest {
			t.Run(format+"/"+mode, func(t *testing.T) {
				e := newPrivacyEnv(t, newBuildEnv, "mstage-docker", "b1", "b2")
				e.env["CI"] = "true"
				args := []string{"--format", format, "--redact", mode, "--build-arg", "CB_ARG=synthetic-1",
					"--cache-to", s3CacheTo, "-o", "type=cacheonly", "."}
				code, out, errOut := e.runDeps(e.inject(mstageRunVertex, printed), "build", args...)
				if code != 0 {
					t.Fatalf("first build: exit = %d (stderr %q)", code, errOut)
				}
				e.checkStreams(mode, out, errOut)
				if !strings.Contains(errOut, "#1 ") {
					t.Fatalf("stderr has no progress:\n%s", errOut)
				}
				if got := strings.Contains(errOut, printed); got != (mode == "off") {
					t.Fatalf("step output shown as printed = %t with --redact %s:\n%s", got, mode, errOut)
				}

				// The second build changes the ENV value: the CB100 evidence
				// must hide it too.
				src, err := os.ReadFile(filepath.Join(e.proj, "Dockerfile"))
				if err != nil {
					t.Fatal(err)
				}
				e.write("Dockerfile", strings.Replace(string(src), "c0ffee-sentinel", "c0ffee-sentinel-2", 1))
				code, out, errOut = e.runDeps(e.deps(), "build", args...)
				if code != 0 {
					t.Fatalf("second build: exit = %d (stderr %q)", code, errOut)
				}
				e.checkStreams(mode, out, errOut)
				if format == "json" {
					reportschema.Validate(t, []byte(out))
					r := reportschema.DecodeStrict(t, []byte(out))
					if !slices.ContainsFunc(r.Causes, func(c report.Cause) bool { return c.Code == "CB100" }) {
						t.Errorf("causes = %+v, want a CB100 for the changed ENV value", r.Causes)
					}
				}
			})
		}
	}
}

func TestBuildFailureNeverPrintsArgValues(t *testing.T) {
	const printed = "failing with synthetic-1"
	for _, format := range buildFormats {
		for _, mode := range redactModesUnderTest {
			t.Run(format+"/"+mode, func(t *testing.T) {
				e := newBuildEnv(t, "fail-docker", "b1")
				e.env["CI"] = "true"
				code, out, errOut := e.runDeps(e.inject(failRunVertex, printed), "build",
					"--format", format, "--redact", mode, "--build-arg", "CB_ARG=synthetic-1", "-o", "type=cacheonly", ".")
				if code != 4 {
					t.Fatalf("exit = %d, want 4 (stderr %q)", code, errOut)
				}
				e.checkStreams(mode, out, errOut)
				if got := strings.Contains(errOut, printed); got != (mode == "off") {
					t.Fatalf("step output shown as printed = %t with --redact %s:\n%s", got, mode, errOut)
				}
			})
		}
	}
}

func TestExplainNeverPrintsArgValues(t *testing.T) {
	cases := []struct {
		caseName, ref string
		want          int
	}{
		{"mstage-docker", refB1, 0},
		{"fail-docker", refFail, 4},
	}
	for _, c := range cases {
		// The record holds the build arg: the test is not vacuous.
		hist, err := os.ReadFile(filepath.Join("testdata", "explain", c.caseName, "b1.history.json"))
		if err != nil {
			t.Fatal(err)
		}
		logs, err := os.ReadFile(filepath.Join("testdata", "explain", c.caseName, "b1.historylogs.rawjson"))
		if err != nil {
			t.Fatal(err)
		}
		if c.caseName == "mstage-docker" && (!bytes.Contains(hist, []byte("synthetic-1")) || !bytes.Contains(logs, []byte("synthetic-1"))) {
			t.Fatalf("%s: the history record and logs no longer hold synthetic-1", c.caseName)
		}
		for _, format := range []string{"text", "json"} {
			for _, mode := range redactModesUnderTest {
				t.Run(c.caseName+"/"+format+"/"+mode, func(t *testing.T) {
					e := newExplainEnv(t, c.caseName)
					e.env["CI"] = "true"
					code, out, errOut := e.explain("--format", format, "--redact", mode, "--ref", c.ref)
					if code != c.want {
						t.Fatalf("exit = %d, want %d (stderr %q)", code, c.want, errOut)
					}
					// explain prints no progress: all of stderr is its own.
					e.noLeak("stdout", out)
					e.noLeak("stderr", errOut)
				})
			}
		}
	}
}

// storeFiles returns the contents of every file under dir, gunzipped.
func storeFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p) //nolint:gosec // a test file
		if err != nil {
			return err
		}
		if strings.HasSuffix(p, ".gz") {
			zr, err := gzip.NewReader(bytes.NewReader(b))
			if err != nil {
				return fmt.Errorf("%s: %w", p, err)
			}
			if b, err = io.ReadAll(zr); err != nil {
				return fmt.Errorf("%s: %w", p, err)
			}
		}
		rel, _ := filepath.Rel(dir, p)
		files[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestStoreFilesHideArgValues(t *testing.T) {
	check := func(t *testing.T, e *buildEnv) {
		t.Helper()
		state, cache := storeFiles(t, e.state), storeFiles(t, e.cache)
		records := 0
		for name := range state {
			if strings.HasSuffix(name, ".json.gz") {
				records++
			}
		}
		hasKey := slices.ContainsFunc(slices.Collect(maps.Keys(state)), func(n string) bool { return strings.HasSuffix(n, "/key.json") })
		_, hasStore := state["store.json"]
		if records == 0 || !hasKey || !hasStore || len(cache) != 1 {
			t.Fatalf("state files %v, cache files %d: want records, key.json, store.json and one hash cache",
				slices.Sorted(maps.Keys(state)), len(cache))
		}
		for name, content := range state {
			e.noLeak("state file "+name, content)
		}
		for name, content := range cache {
			e.noLeak("hash cache file "+name, content)
		}
	}
	buildArgs := []string{"--build-arg", "CB_ARG=synthetic-1", "--cache-to", s3CacheTo, "-o", "type=cacheonly", "."}

	t.Run("build", func(t *testing.T) {
		e := newPrivacyEnv(t, newBuildEnv, "mstage-docker", "b1", "b2")
		for i := range 2 {
			if code, _, errOut := e.run(buildArgs...); code != 0 {
				t.Fatalf("build %d: exit = %d (stderr %q)", i+1, code, errOut)
			}
			e.write("b.txt", "bb\n")
		}
		check(t, e)
	})
	t.Run("explain", func(t *testing.T) {
		e := newPrivacyEnv(t, newExplainEnv, "mstage-docker", "b1")
		e.runner.NoHistory = false // explain reads the record from the history
		if code, _, errOut := e.run(buildArgs...); code != 0 {
			t.Fatalf("build: exit = %d (stderr %q)", code, errOut)
		}
		e.edit("b.txt", "bb\n", b2Started.Add(-100*time.Millisecond))
		if code, _, errOut := e.explain("--ref", refB2); code != 0 {
			t.Fatalf("explain: exit = %d (stderr %q)", code, errOut)
		}
		check(t, e)
	})
}

func TestCacheToSecretNeverShown(t *testing.T) {
	const printed = "cache export with access_key_id=" + sentinelAccessKey + " secret_access_key=" + sentinelSecretKey
	e := newPrivacyEnv(t, newBuildEnv, "mstage-docker", "b1")
	code, out, errOut := e.runDeps(e.inject(mstageRunVertex, printed), "build",
		"--format", "json", "--redact", "off", "--cache-to", s3CacheTo, "--build-arg", "CB_ARG=synthetic-1", "-o", "type=cacheonly", ".")
	if code != 0 {
		t.Fatalf("exit = %d (stderr %q)", code, errOut)
	}
	reportschema.Validate(t, []byte(out))
	r := reportschema.DecodeStrict(t, []byte(out))
	if r.Build == nil || !slices.Equal(r.Build.CacheExports, []report.CacheRef{{Type: "s3"}}) {
		t.Fatalf("build = %+v, want cacheExports [{type: s3}] only", r.Build)
	}
	e.noLeak("stdout", out)
	// Credentials are masked whatever --redact says.
	if !strings.Contains(errOut, "cache export with access_key_id=") {
		t.Fatalf("stderr lacks the step output:\n%s", errOut)
	}
	for _, secret := range []string{sentinelAccessKey, sentinelSecretKey} {
		if strings.Contains(errOut, secret) {
			t.Errorf("stderr with --redact off contains %q:\n%s", secret, errOut)
		}
	}
}

func TestBuildNeverEmitsAbsolutePaths(t *testing.T) {
	e := newPrivacyEnv(t, newBuildEnv, "mstage-docker", "b1", "b1")
	r := e.runJSON(0, "--build-arg", "CB_ARG=synthetic-1", "-f", filepath.Join(e.proj, "Dockerfile"), "-o", "type=cacheonly", e.proj)
	if r.Inputs.Context != "." || r.Inputs.Dockerfile != "Dockerfile" {
		t.Fatalf("inputs = %+v, want context . and Dockerfile", r.Inputs)
	}

	// A Dockerfile outside the context.
	outside := filepath.Join(filepath.Dir(e.proj), "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(filepath.Join(e.proj, "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "Dockerfile"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := e.run("--redact", "on", "--build-arg", "CB_ARG=synthetic-1", "-f", filepath.Join(outside, "Dockerfile"),
		"-o", "type=cacheonly", e.proj)
	if code != 0 {
		t.Fatalf("exit = %d (stderr %q)", code, errOut)
	}
	e.noLeak("stdout", out)
	e.noLeak("stderr", errOut)
	if !strings.Contains(out, "<outside-context>/Dockerfile") {
		t.Errorf("text report does not show the Dockerfile as <outside-context>/Dockerfile:\n%s", out)
	}
}

func TestErrorMessagesHideValues(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string // in stderr
	}{
		{"ambiguous flag", []string{"--build-arg", "CB_ARG=synthetic-1", "--format", "json", "."}, "Error:"},
		{"store scheme", []string{"--store", "oci://x", "--build-arg", "CB_ARG=synthetic-1", "."}, "v0.6"},
		{"bad redact", []string{"--redact", "synthetic", "--build-arg", "CB_ARG=synthetic-1", "."}, "--redact"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newPrivacyEnv(t, newBuildEnv, "mstage-docker", "b1")
			code, out, errOut := e.run(c.args...)
			if code != 1 || !strings.Contains(errOut, c.want) {
				t.Fatalf("exit = %d, stderr %q; want 1 and %q", code, errOut, c.want)
			}
			e.noLeak("stdout", out)
			e.noLeak("stderr", errOut)
		})
	}
	t.Run("unwritable store", func(t *testing.T) {
		e := newPrivacyEnv(t, newBuildEnv, "mstage-docker", "b1")
		e.write("not-a-dir", "x")
		code, out, errOut := e.run("--format", "json", "--store", filepath.Join(e.proj, "not-a-dir"),
			"--build-arg", "CB_ARG=synthetic-1", "-o", "type=cacheonly", ".")
		if code != 0 {
			t.Fatalf("exit = %d (stderr %q)", code, errOut)
		}
		r := reportschema.DecodeStrict(t, []byte(out))
		if !hasNotice(r, report.NoticeAnalysisIncomplete) {
			t.Fatalf("notices = %+v, want the store problem", r.Notices)
		}
		e.noLeak("stdout", out)
		e.noLeak("own stderr lines", ownLines(errOut))
	})
}

func TestShowOutsideContextPaths(t *testing.T) {
	root := t.TempDir()
	ctxDir := filepath.Join(root, "ctx")
	p := &project{contextReal: ctxDir, dockerfileReal: filepath.Join(root, "other", "Dockerfile"), dockerfileDisplay: "../other/Dockerfile"}
	loc := report.Location{File: "../other/Dockerfile", Line: 2, EndLine: 2}
	finding := report.Finding{Code: "CB502", Location: loc, Related: []report.Location{loc, {File: "a.txt"}},
		Fix: &report.Fix{File: "../other/Dockerfile", Edits: []report.Edit{{File: "../other/Dockerfile"}, {File: ".dockerignore"}}}}
	r := &report.Report{
		Inputs:       report.Inputs{Dockerfile: "../other/Dockerfile"},
		Findings:     []report.Finding{finding},
		Causes:       []report.Cause{{Finding: finding}},
		FirstMiss:    &report.StepRef{Location: loc},
		FailedStep:   &report.StepRef{Location: loc},
		Consequences: &report.Consequences{RerunSteps: []int{}, Steps: []report.Consequence{{StepRef: report.StepRef{Location: loc}}}},
	}
	showOutsideContextPaths(r, p)
	const want = "<outside-context>/Dockerfile"
	got := []string{
		r.Inputs.Dockerfile, r.Findings[0].Location.File, r.Findings[0].Related[0].File, r.Findings[0].Fix.File,
		r.Findings[0].Fix.Edits[0].File, r.Causes[0].Location.File, r.Causes[0].Related[0].File, r.FirstMiss.Location.File,
		r.FailedStep.Location.File, r.Consequences.Steps[0].Location.File,
	}
	for i, g := range got {
		if g != want {
			t.Errorf("path %d = %q, want %q", i, g, want)
		}
	}
	if r.Findings[0].Related[1].File != "a.txt" || r.Findings[0].Fix.Edits[1].File != ".dockerignore" {
		t.Errorf("other paths changed: %+v", r.Findings[0])
	}

	// A Dockerfile inside the context keeps its path.
	p.dockerfileReal, p.dockerfileDisplay = filepath.Join(ctxDir, "Dockerfile"), "ctx/Dockerfile"
	r = &report.Report{Inputs: report.Inputs{Dockerfile: "ctx/Dockerfile"}}
	showOutsideContextPaths(r, p)
	if r.Inputs.Dockerfile != "ctx/Dockerfile" {
		t.Errorf("dockerfile inside the context shown as %q", r.Inputs.Dockerfile)
	}
}
