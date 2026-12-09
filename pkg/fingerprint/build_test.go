package fingerprint

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/report"
	"github.com/omerozkilic/cacheblame/pkg/trace"
)

var update = flag.Bool("update", false, "rewrite golden files")

// caseTable builds the context table of a test case by hand, with fixed
// modes, so the golden output is the same on every operating system.
func caseTable(t testing.TB, dir string, ig *buildcontext.Ignore) *buildcontext.Table {
	t.Helper()
	tbl := &buildcontext.Table{ModesReliable: true, XattrsRecorded: true}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			tbl.Entries = append(tbl.Entries, buildcontext.Entry{Type: buildcontext.TypeDir})
			return nil
		}
		if ig != nil {
			if ex, err := ig.Excluded(rel); err != nil || ex {
				return err
			}
		}
		if d.IsDir() {
			tbl.Entries = append(tbl.Entries, buildcontext.Entry{Path: rel, Type: buildcontext.TypeDir, Mode: 0o755})
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		tbl.Entries = append(tbl.Entries, buildcontext.Entry{
			Path: rel, Type: buildcontext.TypeFile, Mode: 0o644, Size: int64(len(b)), Content: sha256.Sum256(b),
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tbl
}

// caseInput is the build input of the test case in testdata/build/<name>
// with a fixed key, id and clock.
func caseInput(t testing.TB, name string, opt dockerfile.BuildOptions) BuildInput {
	t.Helper()
	dir := filepath.Join("testdata", "build", name)
	df, err := os.ReadFile(filepath.Join(dir, "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	ignore, err := os.ReadFile(filepath.Join(dir, ".dockerignore"))
	if err != nil {
		t.Fatal(err)
	}
	ig, err := buildcontext.LoadIgnore(".dockerignore", ignore)
	if err != nil {
		t.Fatal(err)
	}
	in := inlineInput(t, string(df), opt)
	in.Table = caseTable(t, dir, ig)
	in.IgnoreFile, in.IgnoreBytes = ".dockerignore", ignore
	return in
}

// inlineInput is the build input of an inline Dockerfile without a context.
func inlineInput(t testing.TB, src string, opt dockerfile.BuildOptions) BuildInput {
	t.Helper()
	f, err := dockerfile.Parse("Dockerfile", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.Plan(opt)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 8, 10, 20, 1, 0, time.UTC)
	return BuildInput{
		File: f, Plan: plan, Options: opt, DockerfileBytes: []byte(src),
		Keyer: mustKeyer(t, testKey()),
		ID:    "20261208T102001Z-b71e04d2",
		Tool:  "v0.2.0",
		Key:   KeyRef{ID: "0123456789abcdef0123456789abcdef", Target: opt.Target, Platform: "linux/amd64"},
		Build: BuildMeta{
			Ref:         "default/default/rshc4i1wmfblh36fz66p34f6d",
			StartedAt:   start.Format(time.RFC3339),
			CompletedAt: start.Add(9 * time.Second).Format(time.RFC3339),
			Outcome:     "succeeded",
			Builder:     report.Builder{Name: "default", Node: "default", Driver: "docker", BuildKitVersion: "v0.34.2"},
		},
	}
}

func mustBuild(t testing.TB, in BuildInput) *Fingerprint {
	t.Helper()
	fp, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	return fp
}

// encodedJSON encodes fp and returns the decompressed JSON.
func encodedJSON(t testing.TB, fp *Fingerprint) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := Encode(&buf, fp); err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(&buf)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// stepOf returns the fingerprint step numbered n.
func stepOf(t testing.TB, fp *Fingerprint, n int) Step {
	t.Helper()
	for _, st := range fp.Stages {
		for _, s := range st.Steps {
			if s.Step == n {
				return s
			}
		}
	}
	t.Fatalf("no step %d", n)
	return Step{}
}

func TestBuildFingerprintGolden(t *testing.T) {
	in := caseInput(t, "go-multistage", dockerfile.BuildOptions{
		Target: "runtime", Platform: "linux/amd64",
		BuildArgs: map[string]string{"VERSION": "synthetic-1"},
	})
	in.Source = &report.Source{VCS: "git", Commit: "0000000000000000000000000000000000000001", Ref: "refs/heads/main"}
	in.Build.CacheImports = []report.CacheRef{}
	in.Build.CacheExports = []report.CacheRef{}
	in.BaseDigests = map[int]string{1: "sha256:" + strings.Repeat("ab", 32)}
	t0 := time.Date(2026, 12, 8, 10, 20, 2, 0, time.UTC)
	in.TraceSource = trace.SourceRawJSON
	in.Trace = []trace.StepStatus{
		{Step: 10, Cached: false, StartedAt: &t0, DurationMs: 4200, Method: "provenance"},
		{Step: 1, Cached: true, StartedAt: &t0, Method: "provenance"},
		{Step: 9, Cached: false, StartedAt: &t0, DurationMs: 300, Method: "provenance"},
		{Step: 13, NotRun: true},
	}
	got := encodedJSON(t, mustBuild(t, in))

	var pretty bytes.Buffer
	if err := json.Indent(&pretty, got, "", "  "); err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "build", "go-multistage.golden")
	if *update {
		if err := os.WriteFile(golden, pretty.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pretty.Bytes(), want) {
		t.Errorf("fingerprint differs from %s (run with -update and review the diff):\n%s", golden, pretty.String())
	}
}

func TestBuildInstructionDigestIgnoresWhitespaceAndComments(t *testing.T) {
	a := "FROM busybox:1.37\nCOPY a b /dst/\nRUN echo one && \\\n    echo two\nENV A=1 B=2\n"
	b := "# leading comment\n\nFROM   busybox:1.37\n\n# inserted comment\nCOPY   a  b   /dst/   \nRUN   echo one && \\\n# inside the continuation\n    echo two\nENV  A=1   B=2\n"
	fa := mustBuild(t, inlineInput(t, a, dockerfile.BuildOptions{}))
	fb := mustBuild(t, inlineInput(t, b, dockerfile.BuildOptions{}))
	for n := 1; n <= 4; n++ {
		sa, sb := stepOf(t, fa, n), stepOf(t, fb, n)
		if !strings.HasPrefix(sa.Instruction.Digest, "hmac:") {
			t.Fatalf("step %d digest = %q", n, sa.Instruction.Digest)
		}
		if sa.Instruction.Digest != sb.Instruction.Digest {
			t.Errorf("step %d (%s): digests differ after whitespace and comment edits", n, sa.Keyword)
		}
		if sa.Location == sb.Location {
			t.Errorf("step %d: locations should differ, both %+v", n, sa.Location)
		}
	}

	c := strings.Replace(a, "echo two", "echo three", 1)
	fc := mustBuild(t, inlineInput(t, c, dockerfile.BuildOptions{}))
	if stepOf(t, fa, 3).Instruction.Digest == stepOf(t, fc, 3).Instruction.Digest {
		t.Error("an edited RUN keeps its digest")
	}
	if stepOf(t, fa, 2).Instruction.Digest == stepOf(t, fa, 3).Instruction.Digest {
		t.Error("different instructions share a digest")
	}

	// A heredoc body is part of the instruction; its display is not.
	h1 := mustBuild(t, inlineInput(t, "FROM busybox:1.37\nRUN <<EOF\necho one\nEOF\n", dockerfile.BuildOptions{}))
	h2 := mustBuild(t, inlineInput(t, "FROM busybox:1.37\nRUN <<EOF\necho two\nEOF\n", dockerfile.BuildOptions{}))
	if s1, s2 := stepOf(t, h1, 2), stepOf(t, h2, 2); s1.Instruction.Digest == s2.Instruction.Digest || s1.Instruction.Display != "RUN <<EOF" {
		t.Errorf("heredoc steps = %+v and %+v", s1.Instruction, s2.Instruction)
	}
}

func TestBuildValueDigestChangesWithValue(t *testing.T) {
	src := "FROM busybox:1.37\nENV MODE=dev\nRUN echo $MODE\nCOPY a /a\n"
	dev := mustBuild(t, inlineInput(t, src, dockerfile.BuildOptions{}))
	prod := mustBuild(t, inlineInput(t, strings.Replace(src, "MODE=dev", "MODE=prod", 1), dockerfile.BuildOptions{}))

	envDev, envProd := stepOf(t, dev, 2), stepOf(t, prod, 2)
	if envDev.Instruction.Display != envProd.Instruction.Display || envDev.Instruction.Display != "ENV MODE=…" {
		t.Errorf("ENV display = %q and %q, want both %q", envDev.Instruction.Display, envProd.Instruction.Display, "ENV MODE=…")
	}
	if envDev.Values["MODE"] == "" || envDev.Values["MODE"] == envProd.Values["MODE"] {
		t.Errorf("ENV values = %v and %v, want differing MODE digests", envDev.Values, envProd.Values)
	}

	runDev, runProd := stepOf(t, dev, 3), stepOf(t, prod, 3)
	if runDev.Instruction != runProd.Instruction {
		t.Errorf("RUN instruction changed: %+v → %+v", runDev.Instruction, runProd.Instruction)
	}
	if runDev.Values["MODE"] == "" || runDev.Values["MODE"] == runProd.Values["MODE"] {
		t.Errorf("RUN values = %v and %v, want differing MODE digests", runDev.Values, runProd.Values)
	}
	if runDev.Values["MODE"] != envDev.Values["MODE"] {
		t.Error("the same ENV value has different digests on the ENV and the RUN")
	}
	// COPY does not reference MODE, so it cannot observe it.
	if v := stepOf(t, dev, 4).Values; len(v) != 0 {
		t.Errorf("COPY values = %v, want none", v)
	}
}

func TestBuildNoPlainValues(t *testing.T) {
	abs, err := filepath.Abs(filepath.Join("testdata", "build", "go-multistage"))
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range []map[string]string{nil, {"VERSION": "synthetic-1", "GO_VERSION": "9.9.9-sentinel"}} {
		in := caseInput(t, "go-multistage", dockerfile.BuildOptions{Target: "runtime", BuildArgs: args})
		in.ArgOrigins = map[string]string{"GO_VERSION": OriginEnv}
		out := string(encodedJSON(t, mustBuild(t, in)))
		for _, s := range []string{"synthetic-1", "synthetic-default", "9.9.9-sentinel", abs, filepath.ToSlash(abs), `"path":"/`} {
			if strings.Contains(out, s) {
				t.Errorf("%d build args: output contains %q", len(args), s)
			}
		}
	}
}

func TestBuildResolvedOmittedForArgRef(t *testing.T) {
	src := "ARG V=1.36\nFROM busybox:${V} AS a\nRUN true\nFROM busybox:1.37 AS b\nRUN true\n" +
		"FROM busybox@sha256:" + strings.Repeat("0f", 32) + " AS c\nCOPY --from=a / /a\nCOPY --from=b / /b\n"
	fp := mustBuild(t, inlineInput(t, src, dockerfile.BuildOptions{BuildArgs: map[string]string{"V": "synthetic-1"}}))
	if len(fp.Stages) != 3 {
		t.Fatalf("stages = %d, want 3", len(fp.Stages))
	}
	if got := fp.Stages[0].Base; got != (Base{Written: "busybox:${V}"}) {
		t.Errorf("ARG base = %+v, want written only", got)
	}
	if got := fp.Stages[1].Base; got != (Base{Written: "busybox:1.37", Resolved: "busybox:1.37"}) {
		t.Errorf("literal base = %+v", got)
	}
	pinned := "busybox@sha256:" + strings.Repeat("0f", 32)
	if got := fp.Stages[2].Base; got != (Base{Written: pinned, Resolved: pinned, Digest: "sha256:" + strings.Repeat("0f", 32)}) {
		t.Errorf("pinned base = %+v", got)
	}
	// The FROM step observes the ARG through a keyed digest.
	if d := stepOf(t, fp, 1).Values["V"]; d == "" || d != fp.Build.Args["V"].Digest {
		t.Errorf("FROM values = %v, args = %v", stepOf(t, fp, 1).Values, fp.Build.Args)
	}
	if got := fp.Stages[2].Steps[1].Inputs.Sources; len(got) != 1 || got[0].From != "stage:a" {
		t.Errorf("COPY --from=a sources = %+v", got)
	}
}

func TestBuildNamedContextUnsupported(t *testing.T) {
	src := "FROM busybox:1.37\nCOPY --from=extra /x /x\nCOPY local /y\n"
	opt := dockerfile.BuildOptions{NamedContexts: []string{"extra"}}
	in := inlineInput(t, src, opt)
	fp := mustBuild(t, in)
	if got := fp.Build.NamedContexts; len(got) != 1 || got[0] != (NamedContext{Name: "extra", Supported: false}) {
		t.Errorf("named contexts = %+v", got)
	}
	cp := stepOf(t, fp, 2)
	if cp.Inputs == nil || len(cp.Inputs.Sources) != 1 || cp.Inputs.Sources[0].From != "extra" || cp.Inputs.Selection != nil {
		t.Errorf("COPY --from=extra inputs = %+v", cp.Inputs)
	}
	out := string(encodedJSON(t, fp))
	if !strings.Contains(out, `"namedContexts":[{"name":"extra","supported":false}]`) {
		t.Errorf("encoded named contexts missing: %s", out)
	}
	// Without a context table, the context COPY keeps its selector but has
	// no selection digest.
	local := stepOf(t, fp, 3)
	if local.Inputs == nil || local.Inputs.Selection == nil || local.Inputs.Selection.Digest != "" {
		t.Errorf("context COPY without table = %+v", local.Inputs)
	}
}

func TestBuildArgOrigins(t *testing.T) {
	src := "ARG A=1\nARG B=2\nARG C\nFROM busybox:1.37\nARG A\nRUN true\n"
	in := inlineInput(t, src, dockerfile.BuildOptions{BuildArgs: map[string]string{"B": "x", "D": "y"}})
	in.ArgOrigins = map[string]string{"D": OriginEnv}
	fp := mustBuild(t, in)
	want := map[string]string{"A": OriginDefault, "B": OriginCLI, "D": OriginEnv}
	if len(fp.Build.Args) != len(want) {
		t.Fatalf("args = %v, want names %v", fp.Build.Args, want)
	}
	for name, origin := range want {
		a := fp.Build.Args[name]
		if a.Origin != origin || !strings.HasPrefix(a.Digest, "hmac:") {
			t.Errorf("arg %s = %+v, want origin %s", name, a, origin)
		}
	}
	// The stage's ARG A observes the meta default.
	if got := stepOf(t, fp, 2).Values["A"]; got != fp.Build.Args["A"].Digest {
		t.Errorf("ARG A value = %q, want %q", got, fp.Build.Args["A"].Digest)
	}
}

func TestBuildSelectionDigest(t *testing.T) {
	src := "FROM busybox:1.37\nCOPY app/*.txt /cfg/\nCOPY other /other\n"
	table := func(body string) *buildcontext.Table {
		return &buildcontext.Table{ModesReliable: true, XattrsRecorded: true, Entries: []buildcontext.Entry{
			{Type: buildcontext.TypeDir},
			dirEntry("app", 0o755),
			fileEntry("app/a.txt", body, 0o644),
			fileEntry("app/b.bin", "bin", 0o644),
			fileEntry("other", "o", 0o644),
		}}
	}
	build := func(tbl *buildcontext.Table) *Fingerprint {
		in := inlineInput(t, src, dockerfile.BuildOptions{})
		in.Table = tbl
		return mustBuild(t, in)
	}
	base, changed := build(table("a")), build(table("A"))
	sel := stepOf(t, base, 2).Inputs.Selection
	want := Selector{Src: []string{"app/*.txt"}, Wildcard: true, Follow: true}
	if sel == nil || !strings.HasPrefix(sel.Digest, "hmac:") || sel.Selector.Wildcard != want.Wildcard ||
		!sel.Selector.Follow || len(sel.Selector.Src) != 1 || sel.Selector.Src[0] != want.Src[0] {
		t.Fatalf("selection = %+v", sel)
	}
	if sel.Digest == stepOf(t, changed, 2).Inputs.Selection.Digest {
		t.Error("a selected file changed but the selection digest did not")
	}
	if stepOf(t, base, 3).Inputs.Selection.Digest != stepOf(t, changed, 3).Inputs.Selection.Digest {
		t.Error("an unselected file changed the selection digest")
	}
	if base.Context == nil || base.Context.Count != 4 {
		t.Errorf("context = %+v", base.Context)
	}

	missing := build(&buildcontext.Table{Entries: []buildcontext.Entry{{Type: buildcontext.TypeDir}}})
	if s := stepOf(t, missing, 3).Inputs.Selection; s == nil || s.Digest != "" {
		t.Errorf("missing source selection = %+v, want selector without digest", s)
	}
}

func TestBuildRejectsIncompleteInput(t *testing.T) {
	in := inlineInput(t, "FROM busybox:1.37\n", dockerfile.BuildOptions{})
	for name, mut := range map[string]func(*BuildInput){
		"file":  func(in *BuildInput) { in.File = nil },
		"plan":  func(in *BuildInput) { in.Plan = nil },
		"keyer": func(in *BuildInput) { in.Keyer = nil },
	} {
		c := in
		mut(&c)
		if _, err := Build(c); err == nil {
			t.Errorf("no %s: no error", name)
		}
	}
}
