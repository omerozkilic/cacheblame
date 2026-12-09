package analyze

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/fingerprint"
	"github.com/omerozkilic/cacheblame/pkg/report"
	"github.com/omerozkilic/cacheblame/pkg/store"
	"github.com/omerozkilic/cacheblame/pkg/trace"
)

// Context entries of the test tables.
func fileE(p, body string, mode uint16) buildcontext.Entry {
	return buildcontext.Entry{Path: p, Type: buildcontext.TypeFile, Mode: mode, Size: int64(len(body)), Content: sha256.Sum256([]byte(body))}
}

func dirE(p string, mode uint16) buildcontext.Entry {
	return buildcontext.Entry{Path: p, Type: buildcontext.TypeDir, Mode: mode}
}

func linkE(p, target string) buildcontext.Entry {
	return buildcontext.Entry{Path: p, Type: buildcontext.TypeSymlink, Link: target}
}

func withXattr(e buildcontext.Entry, v string) buildcontext.Entry {
	e.Xattrs, e.HasXattrs = sha256.Sum256([]byte(v)), true
	return e
}

// ctxTable returns a scanned-looking table of entries (the root added).
func ctxTable(entries ...buildcontext.Entry) *buildcontext.Table {
	t := &buildcontext.Table{
		Entries:        append([]buildcontext.Entry{{Type: buildcontext.TypeDir}}, entries...),
		ModesReliable:  true,
		XattrsRecorded: true,
	}
	slices.SortFunc(t.Entries, func(a, b buildcontext.Entry) int { return strings.Compare(a.Path, b.Path) })
	return t
}

// ctxBuild describes a build pair of one Dockerfile: the baseline and the
// current context tables, the miss root and the ignore file now.
type ctxBuild struct {
	dockerfile string
	opt        dockerfile.BuildOptions
	base, cur  *buildcontext.Table
	root       int
	ignore     string // current ignore file contents; "" for none
}

const appDockerfile = "FROM alpine AS app\nCOPY app /app\nRUN true\n"

// input fingerprints both builds and returns the analysis input of the
// current one: steps before root cached, root and later steps executed,
// baseline tied, steps mapped by provenance.
func (b ctxBuild) input(t *testing.T) Input {
	t.Helper()
	f, err := dockerfile.Parse("Dockerfile", []byte(b.dockerfile))
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.Plan(b.opt)
	if err != nil {
		t.Fatal(err)
	}
	var ig *buildcontext.Ignore
	if b.ignore != "" {
		if ig, err = buildcontext.LoadIgnore(".dockerignore", []byte(b.ignore)); err != nil {
			t.Fatal(err)
		}
	}
	fingerprintOf := func(id string, tbl *buildcontext.Table) *fingerprint.Fingerprint {
		fp, err := fingerprint.Build(fingerprint.BuildInput{
			File: f, Plan: p, Options: b.opt, Table: tbl, DockerfileBytes: []byte(b.dockerfile),
			Keyer: captureKey(t), ID: id, Tool: "v0.2.0",
			Build: fingerprint.BuildMeta{Builder: report.Builder{Name: "default", Node: "default"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return fp
	}
	var specs []vspec
	for n := 1; n <= p.Of; n++ {
		s := vspec{step: n, cached: n < b.root, startMs: int64(n) * 10, durMs: 5}
		if n > 1 {
			s.inputs = []int{n - 1}
		}
		specs = append(specs, s)
	}
	tr, m := fakeTrace(specs)
	return Input{
		Command: "build",
		Tool:    report.Tool{Name: "cacheblame", Version: "v0.2.0"},
		Inputs:  report.Inputs{Context: ".", Dockerfile: "Dockerfile"},
		Build:   report.Build{Builder: report.Builder{Name: "default", Node: "default"}},
		Current: fingerprintOf("cur", b.cur),
		Baseline: store.Selection{
			Baseline: fingerprintOf("base", b.base), TiedBy: report.TiedBySameBuilder,
		},
		Trace: tr, Mapping: m, Roots: []trace.Root{{Step: b.root, Digest: vdigest(b.root)}},
		Plan: p, File: f, Ignore: ig,
	}
}

// contextCauses runs the analysis with the context rule only.
func contextCauses(t *testing.T, in Input) []report.Cause {
	t.Helper()
	withRules(t, nil, contextRule{})
	return run(t, in).Causes
}

func evidence(t *testing.T, c report.Cause) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(c.Evidence, &m); err != nil {
		t.Fatalf("%s evidence %s: %v", c.Code, c.Evidence, err)
	}
	return m
}

// wantEvidence checks a cause's evidence against the JSON want.
func wantEvidence(t *testing.T, c report.Cause, want string) {
	t.Helper()
	var w map[string]any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if got := evidence(t, c); !reflect.DeepEqual(got, w) {
		t.Errorf("%s evidence = %s, want %s", c.Code, c.Evidence, want)
	}
}

func causeCodes(cs []report.Cause) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Code)
	}
	return out
}

func onlyCause(t *testing.T, cs []report.Cause, code string) report.Cause {
	t.Helper()
	if len(cs) != 1 || cs[0].Code != code {
		t.Fatalf("causes = %v, want one %s: %+v", causeCodes(cs), code, cs)
	}
	return cs[0]
}

func TestCB001Content(t *testing.T) {
	in := ctxBuild{
		dockerfile: appDockerfile, root: 2,
		base: ctxTable(dirE("app", 0o755), fileE("app/a.txt", "1", 0o644), fileE("app/b.txt", "1", 0o644), fileE("other.txt", "1", 0o644)),
		cur:  ctxTable(dirE("app", 0o755), fileE("app/a.txt", "2", 0o644), fileE("app/b.txt", "1", 0o644), fileE("other.txt", "2", 0o644)),
	}.input(t)
	c := onlyCause(t, contextCauses(t, in), "CB001")
	wantEvidence(t, c, `{"paths":["app/a.txt"],"total":1}`)
	if c.Step != 2 || c.Location.Line != 2 || c.Confidence != report.ConfidenceLikely || c.Severity != report.SeverityNote {
		t.Errorf("cause = %+v, want step 2, line 2, likely note", c)
	}
	if want := "COPY app /app on line 2 missed because the content of 1 file changed: app/a.txt"; c.Summary != want {
		t.Errorf("summary = %q, want %q", c.Summary, want)
	}
}

func TestCB001SymlinkRetarget(t *testing.T) {
	in := ctxBuild{
		dockerfile: appDockerfile, root: 2,
		base: ctxTable(dirE("app", 0o755), fileE("app/a.txt", "1", 0o644), linkE("app/cur", "a.txt")),
		cur:  ctxTable(dirE("app", 0o755), fileE("app/a.txt", "1", 0o644), linkE("app/cur", "b.txt")),
	}.input(t)
	c := onlyCause(t, contextCauses(t, in), "CB001")
	wantEvidence(t, c, `{"paths":["app/cur"],"total":1}`)
}

func TestCB001DockerfileUnderCopyDot(t *testing.T) {
	const df = "FROM alpine\nCOPY . /src\nRUN true\n"
	in := ctxBuild{
		dockerfile: df, root: 2,
		base: ctxTable(fileE("Dockerfile", "FROM alpine\n", 0o644), fileE(".dockerignore", ".git\n", 0o644), fileE("main.go", "1", 0o644)),
		cur:  ctxTable(fileE("Dockerfile", df, 0o644), fileE(".dockerignore", ".git\nbin\n", 0o644), fileE("main.go", "1", 0o644)),
	}.input(t)
	c := onlyCause(t, contextCauses(t, in), "CB001")
	wantEvidence(t, c, `{"paths":[".dockerignore","Dockerfile"],"total":2}`)
}

func TestCB002ModeOnly(t *testing.T) {
	in := ctxBuild{
		dockerfile: appDockerfile, root: 2,
		base: ctxTable(dirE("app", 0o755), fileE("app/run.sh", "x", 0o644), fileE("app/a.txt", "1", 0o644)),
		cur:  ctxTable(dirE("app", 0o755), fileE("app/run.sh", "x", 0o755), fileE("app/a.txt", "1", 0o600)),
	}.input(t)
	c := onlyCause(t, contextCauses(t, in), "CB002")
	wantEvidence(t, c, `{"changes":[
		{"path":"app/a.txt","attribute":"mode","before":"0644","after":"0600"},
		{"path":"app/run.sh","attribute":"mode","before":"0644","after":"0755"}],"total":2}`)
	if c.Confidence != report.ConfidenceLikely || c.Severity != report.SeverityWarning {
		t.Errorf("cause = %+v, want a likely warning", c)
	}
	if want := "COPY app /app on line 2 missed because the mode of 2 files changed: app/a.txt (0644 to 0600), app/run.sh (0644 to 0755)"; c.Summary != want {
		t.Errorf("summary = %q, want %q", c.Summary, want)
	}

	t.Run("content and mode is a content change", func(t *testing.T) {
		in := ctxBuild{
			dockerfile: appDockerfile, root: 2,
			base: ctxTable(dirE("app", 0o755), fileE("app/run.sh", "x", 0o644)),
			cur:  ctxTable(dirE("app", 0o755), fileE("app/run.sh", "y", 0o755)),
		}.input(t)
		c := onlyCause(t, contextCauses(t, in), "CB001")
		wantEvidence(t, c, `{"paths":["app/run.sh"],"total":1}`)
	})
}

func TestCB002DirModeIsPossible(t *testing.T) {
	in := ctxBuild{
		dockerfile: appDockerfile, root: 2,
		base: ctxTable(dirE("app", 0o755), fileE("app/a.txt", "1", 0o644), fileE("app/b.txt", "1", 0o644)),
		cur:  ctxTable(dirE("app", 0o775), fileE("app/a.txt", "1", 0o644), withXattr(fileE("app/b.txt", "1", 0o644), "user.x")),
	}.input(t)
	c := onlyCause(t, contextCauses(t, in), "CB002")
	wantEvidence(t, c, `{"changes":[
		{"path":"app","attribute":"mode","before":"0755","after":"0775","note":"depends on sync history"},
		{"path":"app/b.txt","attribute":"xattr","before":"…","after":"…","note":"depends on sync history"}],"total":2}`)
	if c.Confidence != report.ConfidencePossible {
		t.Errorf("confidence = %s, want possible", c.Confidence)
	}

	t.Run("listed after file modes", func(t *testing.T) {
		in := ctxBuild{
			dockerfile: appDockerfile, root: 2,
			base: ctxTable(dirE("app", 0o755), fileE("app/z.sh", "1", 0o644)),
			cur:  ctxTable(dirE("app", 0o700), fileE("app/z.sh", "1", 0o755)),
		}.input(t)
		c := onlyCause(t, contextCauses(t, in), "CB002")
		wantEvidence(t, c, `{"changes":[
			{"path":"app/z.sh","attribute":"mode","before":"0644","after":"0755"},
			{"path":"app","attribute":"mode","before":"0755","after":"0700","note":"depends on sync history"}],"total":2}`)
		if c.Confidence != report.ConfidenceLikely {
			t.Errorf("confidence = %s, want likely", c.Confidence)
		}
	})
}

func TestCB002WindowsModesArePossible(t *testing.T) {
	b := ctxBuild{
		dockerfile: appDockerfile, root: 2,
		base: ctxTable(dirE("app", 0o755), fileE("app/a.txt", "1", 0o644)),
		cur:  ctxTable(dirE("app", 0o755), fileE("app/a.txt", "1", 0o444)),
	}
	b.cur.ModesReliable = false
	c := onlyCause(t, contextCauses(t, b.input(t)), "CB002")
	wantEvidence(t, c, `{"changes":[{"path":"app/a.txt","attribute":"mode","before":"0644","after":"0444"}],"total":1}`)
	if c.Confidence != report.ConfidencePossible {
		t.Errorf("confidence = %s, want possible", c.Confidence)
	}
}

func TestCB003AddRemoveRename(t *testing.T) {
	in := ctxBuild{
		dockerfile: appDockerfile, root: 2,
		base: ctxTable(dirE("app", 0o755), fileE("app/old.txt", "1", 0o644), fileE("app/keep.txt", "1", 0o644)),
		cur:  ctxTable(dirE("app", 0o755), fileE("app/new.txt", "1", 0o644), fileE("app/keep.txt", "1", 0o644), dirE("app/empty", 0o755)),
	}.input(t)
	c := onlyCause(t, contextCauses(t, in), "CB003")
	wantEvidence(t, c, `{"added":["app/empty","app/new.txt"],"removed":["app/old.txt"],"addedTotal":2,"removedTotal":1}`)
	if want := "COPY app /app on line 2 missed because the set of copied paths changed: 2 added (app/empty, app/new.txt), 1 removed (app/old.txt)"; c.Summary != want {
		t.Errorf("summary = %q, want %q", c.Summary, want)
	}

	t.Run("a new directory is listed by its files", func(t *testing.T) {
		in := ctxBuild{
			dockerfile: appDockerfile, root: 2,
			base: ctxTable(dirE("app", 0o755), fileE("app/a.txt", "1", 0o644)),
			cur:  ctxTable(dirE("app", 0o755), fileE("app/a.txt", "1", 0o644), dirE("app/sub", 0o755), fileE("app/sub/x", "1", 0o644)),
		}.input(t)
		c := onlyCause(t, contextCauses(t, in), "CB003")
		wantEvidence(t, c, `{"added":["app/sub/x"],"removed":[],"addedTotal":1,"removedTotal":0}`)
	})
}

func TestCB003IgnoreFileEdit(t *testing.T) {
	in := ctxBuild{
		dockerfile: appDockerfile, root: 2, ignore: "app/b.txt\n",
		base: ctxTable(dirE("app", 0o755), fileE("app/a.txt", "1", 0o644), fileE("app/b.txt", "1", 0o644), fileE(".dockerignore", "", 0o644)),
		cur:  ctxTable(dirE("app", 0o755), fileE("app/a.txt", "1", 0o644), fileE(".dockerignore", "app/b.txt\n", 0o644)),
	}.input(t)
	c := onlyCause(t, contextCauses(t, in), "CB003")
	wantEvidence(t, c, `{"added":[],"removed":["app/b.txt"],"addedTotal":0,"removedTotal":1}`)
}

// designContext returns the context tables of design §6: main.go edited and
// coverage/coverage.out created; .dockerignore holds only .git.
func designContext() (base, cur *buildcontext.Table) {
	common := []buildcontext.Entry{
		fileE("Dockerfile", designDockerfile, 0o644), fileE(".dockerignore", ".git\n", 0o644),
		fileE("go.mod", "module x\n", 0o644), fileE("go.sum", "", 0o644),
		dirE("cmd", 0o755), dirE("cmd/app", 0o755),
	}
	base = ctxTable(append(slices.Clone(common), fileE("cmd/app/main.go", "package main\n", 0o644))...)
	cur = ctxTable(append(slices.Clone(common), fileE("cmd/app/main.go", "package main // edited\n", 0o644),
		dirE("coverage", 0o755), fileE("coverage/coverage.out", "mode: set\n", 0o644))...)
	return base, cur
}

func TestCB010CoverageChange(t *testing.T) {
	base, cur := designContext()
	in := ctxBuild{
		dockerfile: designDockerfile, root: 5, ignore: ".git\n",
		opt:  dockerfile.BuildOptions{Target: "runtime", BuildArgs: map[string]string{"GO_VERSION": "1.24"}},
		base: base, cur: cur,
	}.input(t)
	causes := contextCauses(t, in)
	if got := causeCodes(causes); !reflect.DeepEqual(got, []string{"CB001", "CB010"}) {
		t.Fatalf("causes = %v, want CB001, CB010", got)
	}
	// The causes of the design example, verbatim.
	const want = `[
  {"code":"CB001","title":"File content changed","severity":"note","confidence":"likely","summary":"COPY . . on line 6 missed because the content of 1 file changed: cmd/app/main.go","location":{"file":"Dockerfile","line":6,"endLine":6},"step":5,"evidence":{"paths":["cmd/app/main.go"],"total":1},"docs":"https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB001.md"},
  {"code":"CB010","title":"Likely-ignorable path in the build context","severity":"note","confidence":"likely","summary":"COPY . . on line 6 also missed because coverage changed (1 file added); coverage is not excluded by .dockerignore","location":{"file":"Dockerfile","line":6,"endLine":6},"related":[{"file":".dockerignore","line":1,"endLine":1,"role":"fix-target"}],"step":5,"evidence":{"path":"coverage","class":"cache","changedPaths":["coverage/coverage.out"],"changedTotal":1},"fix":{"kind":"dockerignore-append","safe":true,"description":"Add \"coverage\" to .dockerignore","file":".dockerignore","lines":["coverage"],"edits":[{"file":".dockerignore","startLine":1,"endLine":1,"replacement":[".git","coverage"]}]},"docs":"https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB010.md"}]`
	got, err := json.Marshal(causes)
	if err != nil {
		t.Fatal(err)
	}
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("causes =\n%s\nwant\n%s", got, want)
	}

	t.Run("ignored candidate is not CB010", func(t *testing.T) {
		in := in
		ig, err := buildcontext.LoadIgnore(".dockerignore", []byte(".git\ncoverage\n"))
		if err != nil {
			t.Fatal(err)
		}
		in.Ignore = ig
		causes := contextCauses(t, in)
		if got := causeCodes(causes); !reflect.DeepEqual(got, []string{"CB001", "CB003"}) {
			t.Errorf("causes = %v, want CB001, CB003", got)
		}
	})
	t.Run("severity by class", func(t *testing.T) {
		base, cur := designContext()
		cur.Entries = append(cur.Entries, dirE("node_modules", 0o755), fileE("node_modules/x.js", "1", 0o644))
		slices.SortFunc(cur.Entries, func(a, b buildcontext.Entry) int { return strings.Compare(a.Path, b.Path) })
		in := ctxBuild{
			dockerfile: designDockerfile, root: 5, ignore: ".git\n",
			opt:  dockerfile.BuildOptions{Target: "runtime", BuildArgs: map[string]string{"GO_VERSION": "1.24"}},
			base: base, cur: cur,
		}.input(t)
		causes := contextCauses(t, in)
		if got := causeCodes(causes); !reflect.DeepEqual(got, []string{"CB001", "CB010", "CB010"}) {
			t.Fatalf("causes = %v, want CB001, CB010, CB010", got)
		}
		if causes[1].Severity != report.SeverityNote || causes[2].Severity != report.SeverityWarning {
			t.Errorf("severities = %s, %s; want note (coverage), warning (node_modules)", causes[1].Severity, causes[2].Severity)
		}
	})
}

func TestCB010CreatesIgnoreFile(t *testing.T) {
	in := ctxBuild{
		dockerfile: "FROM alpine\nCOPY . /src\n", root: 2,
		base: ctxTable(fileE("main.go", "1", 0o644)),
		cur:  ctxTable(fileE("main.go", "1", 0o644), dirE(".idea", 0o755), fileE(".idea/workspace.xml", "1", 0o644)),
	}.input(t)
	c := onlyCause(t, contextCauses(t, in), "CB010")
	wantEvidence(t, c, `{"path":".idea","class":"editor","changedPaths":[".idea/workspace.xml"],"changedTotal":1}`)
	want := &report.Fix{
		Kind: report.FixDockerignoreAppend, Safe: true,
		Description: `Create .dockerignore excluding ".idea"`,
		File:        ".dockerignore", Lines: []string{".idea"},
		Edits: []report.Edit{{File: ".dockerignore", Create: true, Replacement: []string{".idea"}}},
	}
	if !reflect.DeepEqual(c.Fix, want) {
		t.Errorf("fix = %+v, want %+v", c.Fix, want)
	}
	if len(c.Related) != 0 {
		t.Errorf("related = %+v, want none", c.Related)
	}
	if want := "COPY . /src on line 2 missed because .idea changed (1 file added); there is no ignore file to exclude it"; c.Summary != want {
		t.Errorf("summary = %q, want %q", c.Summary, want)
	}
}

func TestContextCausesNeverIncludeValues(t *testing.T) {
	const sentinel = "cbsentinel-0123456789abcdef"
	df := "FROM alpine\nARG TOKEN=" + sentinel + "\nCOPY --chown=${TOKEN} app /app\n"
	in := ctxBuild{
		dockerfile: df, root: 3,
		opt:  dockerfile.BuildOptions{BuildArgs: map[string]string{"TOKEN": sentinel}},
		base: ctxTable(dirE("app", 0o755), fileE("app/a.txt", sentinel+"-1", 0o644), fileE("app/b", "1", 0o644), withXattr(fileE("app/c", "1", 0o644), sentinel)),
		cur: ctxTable(dirE("app", 0o700), fileE("app/a.txt", sentinel+"-2", 0o644), fileE("app/b", "1", 0o755), withXattr(fileE("app/c", "1", 0o644), sentinel+"x"),
			dirE("app/coverage", 0o755), fileE("app/coverage/x", sentinel, 0o644)),
	}.input(t)
	causes := contextCauses(t, in)
	if got := causeCodes(causes); !reflect.DeepEqual(got, []string{"CB001", "CB002", "CB010"}) {
		t.Fatalf("causes = %v, want CB001, CB002, CB010", got)
	}
	b, err := json.Marshal(causes)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, sentinel) || strings.Contains(s, "sha256") || strings.Contains(s, "hmac") {
		t.Errorf("causes carry a value or digest: %s", s)
	}
	for _, e := range in.Current.Context.Dirs {
		for _, n := range e.Files {
			if n.Hash != "" && strings.Contains(s, n.Hash) || n.Xattrs != "" && strings.Contains(s, n.Xattrs) {
				t.Errorf("causes carry a recorded digest: %s", s)
			}
		}
	}
}

func TestPathsCapAt20(t *testing.T) {
	var base, cur []buildcontext.Entry
	base = append(base, dirE("app", 0o755))
	cur = append(cur, dirE("app", 0o755))
	for i := range 25 {
		p := fmt.Sprintf("app/f%02d", i)
		base = append(base, fileE(p, "1", 0o644), fileE(p+".x", "1", 0o644), fileE(p+".old", "1", 0o644))
		cur = append(cur, fileE(p, "2", 0o644), fileE(p+".x", "1", 0o755), fileE(p+".new", "1", 0o644))
	}
	in := ctxBuild{dockerfile: appDockerfile, root: 2, base: ctxTable(base...), cur: ctxTable(cur...)}.input(t)
	causes := contextCauses(t, in)
	if got := causeCodes(causes); !reflect.DeepEqual(got, []string{"CB001", "CB002", "CB003"}) {
		t.Fatalf("causes = %v, want CB001, CB002, CB003", got)
	}
	e1, e2, e3 := evidence(t, causes[0]), evidence(t, causes[1]), evidence(t, causes[2])
	for _, c := range []struct {
		name  string
		list  any
		total any
	}{
		{"CB001 paths", e1["paths"], e1["total"]},
		{"CB002 changes", e2["changes"], e2["total"]},
		{"CB003 added", e3["added"], e3["addedTotal"]},
		{"CB003 removed", e3["removed"], e3["removedTotal"]},
	} {
		if l, _ := c.list.([]any); len(l) != 20 || c.total != float64(25) {
			t.Errorf("%s: %d listed, total %v; want 20 of 25", c.name, len(l), c.total)
		}
	}
	if want := "app/f00, app/f01, app/f02 and 22 more"; !strings.HasSuffix(causes[0].Summary, want) {
		t.Errorf("summary = %q, want suffix %q", causes[0].Summary, want)
	}
}

func TestContextRuleSkipsOtherRoots(t *testing.T) {
	// A RUN root and a context COPY whose selection did not change get no
	// context cause.
	in := ctxBuild{
		dockerfile: appDockerfile, root: 3,
		base: ctxTable(dirE("app", 0o755), fileE("app/a.txt", "1", 0o644), fileE("x", "1", 0o644)),
		cur:  ctxTable(dirE("app", 0o755), fileE("app/a.txt", "1", 0o644), fileE("x", "2", 0o644)),
	}.input(t)
	if causes := contextCauses(t, in); len(causes) != 0 {
		t.Errorf("causes = %+v, want none", causes)
	}
	in.Roots = []trace.Root{{Step: 2, Digest: vdigest(2)}}
	if causes := contextCauses(t, in); len(causes) != 0 {
		t.Errorf("causes = %+v, want none for an unchanged selection", causes)
	}
}

// TestContextRuleOnCaptures runs the registered rules on the recorded
// builds: the root COPY of b.txt gets CB001 for b.txt.
func TestContextRuleOnCaptures(t *testing.T) {
	if !slices.ContainsFunc(causeRules, func(r causeRule) bool { _, ok := r.(contextRule); return ok }) {
		t.Fatal("contextRule is not registered")
	}
	for _, c := range captureCases {
		t.Run(c.name, func(t *testing.T) {
			r := run(t, captureInput(t, c))
			var got []report.Cause
			for _, cause := range r.Causes {
				if cause.Step == c.firstMiss {
					got = append(got, cause)
				}
			}
			cause := onlyCause(t, got, "CB001")
			wantEvidence(t, cause, `{"paths":["b.txt"],"total":1}`)
			if cause.Confidence != c.confidence {
				t.Errorf("confidence = %s, want %s", cause.Confidence, c.confidence)
			}
		})
	}
}
