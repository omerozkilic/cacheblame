package scenario

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const buildScenarios = "../../testdata/scenarios/build"

// buildScenariosEnv enables the scenarios that build against real BuildKit.
const buildScenariosEnv = "CACHEBLAME_BUILD_SCENARIOS"

func TestBuildScenarioFilesValid(t *testing.T) {
	for _, name := range scenarioDirs(t, buildScenarios) {
		t.Run(name, func(t *testing.T) {
			if _, err := LoadBuildScenario(filepath.Join(buildScenarios, name)); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestBuildScenarios(t *testing.T) {
	if os.Getenv(buildScenariosEnv) != "1" {
		t.Skipf("set %s=1 to build the scenarios against real BuildKit", buildScenariosEnv)
	}
	if out, err := exec.CommandContext(t.Context(), "docker", "buildx", "version").CombinedOutput(); err != nil {
		t.Skipf("docker buildx is not available: %v: %s", err, out)
	}
	root, err := filepath.Abs(buildScenarios)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range scenarioDirs(t, root) {
		t.Run(name, func(t *testing.T) {
			RunBuild(t, filepath.Join(root, name))
		})
	}
}

// validProject is a project that passes the Dockerfile checks.
const validDockerfile = `FROM busybox AS base
RUN echo @NONCE@
ARG CB_SENTINEL
RUN echo "$CB_SENTINEL"

FROM base AS derived
RUN true

FROM scratch
COPY --from=derived /bin/true /true
`

const validScenario = `{
  "description": "d",
  "steps": [
    {"cacheblame": ["build", "--format", "json", "--redact", "on", "--", "--build-arg", "CB_SENTINEL=@SENTINEL@", "."], "exitCode": 0},
    {"mutate": [{"op": "write", "path": "a.txt", "content": "v2\n"}]},
    {"docker": ["buildx", "build", "--build-arg", "CB_SENTINEL=@SENTINEL@", "."], "exitCode": 0},
    {"cacheblame": ["explain", "--format=json"], "exitCode": 0, "expect": true}
  ],
  "expectCauses": [{"code": "CB001", "step": 4, "confidence": "likely"}]
}`

// writeScenario writes a scenario directory with the given scenario.json
// and project Dockerfile under a temporary directory and returns it.
func writeScenario(t *testing.T, name, scenarioJSON, dockerfile string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(filepath.Join(dir, projectDir), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, scenarioFile), []byte(scenarioJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, projectDir, "Dockerfile"), []byte(dockerfile), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLoadBuildScenarioAcceptsValid(t *testing.T) {
	dir := writeScenario(t, "CB001-valid", validScenario, validDockerfile)
	sc, err := LoadBuildScenario(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.Steps) != 4 || !sc.Steps[3].Expect || len(sc.ExpectCauses) != 1 {
		t.Errorf("scenario = %+v", sc)
	}
}

func TestLoadBuildScenarioRejects(t *testing.T) {
	replace := func(old, repl string) string { return strings.Replace(validScenario, old, repl, 1) }
	tests := []struct {
		name, dir, scenario, dockerfile, want string
	}{
		{"bad name", "cb001-x", validScenario, validDockerfile, "name"},
		{"unknown field", "CB001-x", replace(`"description"`, `"extra": 1, "description"`), validDockerfile, "unknown field"},
		{"no description", "CB001-x", replace(`"description": "d"`, `"description": ""`), validDockerfile, "description"},
		{"no expect step", "CB001-x", replace(`, "expect": true`, ``), validDockerfile, "exactly one"},
		{"two expect steps", "CB001-x", replace(`"exitCode": 0},`, `"exitCode": 0, "expect": true},`), validDockerfile, "exactly one"},
		{"expect on text report", "CB001-x", replace(`"--format=json"], "exitCode": 0, "expect"`, `"--format=text"], "exitCode": 0, "expect"`), validDockerfile, "JSON"},
		{"two kinds in one step", "CB001-x", replace(`{"mutate": [`, `{"docker": ["version"], "mutate": [`), validDockerfile, "exactly one of"},
		{"empty step", "CB001-x", replace(`{"mutate": [{"op": "write", "path": "a.txt", "content": "v2\n"}]}`, `{}`), validDockerfile, "exactly one of"},
		{"exit code on mutate", "CB001-x", replace(`"content": "v2\n"}]}`, `"content": "v2\n"}], "exitCode": 1}`), validDockerfile, "exitCode"},
		{"unknown op", "CB001-x", replace(`"op": "write"`, `"op": "touch"`), validDockerfile, "op"},
		{"path escapes", "CB001-x", replace(`"path": "a.txt"`, `"path": "../a.txt"`), validDockerfile, "path"},
		{"absolute path", "CB001-x", replace(`"path": "a.txt"`, `"path": "/a.txt"`), validDockerfile, "path"},
		{"build without sentinel", "CB001-x", replace(`"--build-arg", "CB_SENTINEL=@SENTINEL@", "."]`, `"."]`), validDockerfile, "CB_SENTINEL=@SENTINEL@"},
		{"docker build without sentinel", "CB001-x", replace(`["buildx", "build", "--build-arg", "CB_SENTINEL=@SENTINEL@", "."]`, `["buildx", "build", "."]`), validDockerfile, "CB_SENTINEL=@SENTINEL@"},
		{"bad cause", "CB001-x", replace(`"confidence": "likely"`, `"confidence": "sure"`), validDockerfile, "confidence"},
		{"stage without nonce", "CB001-x", validScenario, strings.Replace(validDockerfile, "RUN echo @NONCE@\n", "", 1), "RUN echo @NONCE@"},
		{"nonce not first", "CB001-x", validScenario, strings.Replace(validDockerfile, "RUN echo @NONCE@\nARG CB_SENTINEL\n", "ARG CB_SENTINEL\nRUN echo @NONCE@\n", 1), "RUN echo @NONCE@"},
		{"sentinel not declared", "CB001-x", validScenario, strings.Replace(validDockerfile, "ARG CB_SENTINEL\n", "", 1), "CB_SENTINEL"},
		{"sentinel not used", "CB001-x", validScenario, strings.Replace(validDockerfile, `RUN echo "$CB_SENTINEL"`, `RUN true`, 1), "CB_SENTINEL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeScenario(t, tt.dir, tt.scenario, tt.dockerfile)
			_, err := LoadBuildScenario(dir)
			if err == nil {
				t.Fatal("LoadBuildScenario succeeded")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %q does not mention %q", err, tt.want)
			}
		})
	}
}

func TestSubstitute(t *testing.T) {
	p := placeholders{nonce: "n1-CB001-x", sentinel: "cbsentinel-00ff"}
	got := p.substitute("RUN echo @NONCE@ --build-arg A=@SENTINEL@ @NONCE@")
	if want := "RUN echo n1-CB001-x --build-arg A=cbsentinel-00ff n1-CB001-x"; got != want {
		t.Errorf("substitute = %q, want %q", got, want)
	}
}

func TestNewPlaceholders(t *testing.T) {
	a, err := newPlaceholders("CB001-x")
	if err != nil {
		t.Fatal(err)
	}
	b, err := newPlaceholders("CB001-x")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(a.nonce, "-CB001-x") || !strings.HasPrefix(a.sentinel, "cbsentinel-") {
		t.Errorf("placeholders = %+v", a)
	}
	if a.nonce == b.nonce || a.sentinel == b.sentinel {
		t.Errorf("placeholders repeat: %+v %+v", a, b)
	}
}

func TestMutate(t *testing.T) {
	dir := t.TempDir()
	p := placeholders{nonce: "n1", sentinel: "s1"}
	steps := [][]Mutation{
		{{Op: "mkdir", Path: "d/e"}},
		{{Op: "write", Path: "d/a.txt", Content: "v1 @NONCE@\n"}},
		{{Op: "append", Path: "d/a.txt", Content: "more\n"}},
		{{Op: "write", Path: "b.txt", Content: "b"}, {Op: "rename", Path: "b.txt", To: "d/e/c.txt"}},
		{{Op: "chmod", Path: "d/e/c.txt", Mode: "0755"}},
		{{Op: "write", Path: "gone.txt", Content: "x"}, {Op: "remove", Path: "gone.txt"}},
	}
	if runtime.GOOS != "windows" { // symlinks need a privilege there
		steps = append(steps, []Mutation{{Op: "symlink", Path: "link", To: "d/a.txt"}})
	}
	for _, ms := range steps {
		if err := mutate(dir, ms, p); err != nil {
			t.Fatal(err)
		}
	}
	read := func(rel string) string {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if got := read("d/a.txt"); got != "v1 n1\nmore\n" {
		t.Errorf("d/a.txt = %q", got)
	}
	if got := read("d/e/c.txt"); got != "b" {
		t.Errorf("d/e/c.txt = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "gone.txt")); !os.IsNotExist(err) {
		t.Errorf("gone.txt: %v", err)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(dir, "d", "e", "c.txt"))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o755 {
			t.Errorf("mode = %v", fi.Mode())
		}
		target, err := os.Readlink(filepath.Join(dir, "link"))
		if err != nil {
			t.Fatal(err)
		}
		if target != filepath.FromSlash("d/a.txt") {
			t.Errorf("link -> %q", target)
		}
	}
}

func TestSentinelScan(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plain.json"), []byte(`{"a":"clean"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if found, err := filesContaining(dir, "cbsentinel-00ff"); err != nil || len(found) != 0 {
		t.Fatalf("clean dir: %v %v", found, err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "r.json.gz"), gzipped(t, "x cbsentinel-00ff y"), 0o600); err != nil {
		t.Fatal(err)
	}
	found, err := filesContaining(dir, "cbsentinel-00ff")
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0] != "sub/r.json.gz" {
		t.Errorf("found = %v", found)
	}
}

func gzipped(t *testing.T, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	if _, err := zw.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCausesMatch(t *testing.T) {
	a := ExpectCause{Code: "CB001", Step: 5, Confidence: "likely"}
	b := ExpectCause{Code: "CB900", Step: 7, Confidence: "possible", Reason: "no-input-change"}
	tests := []struct {
		name      string
		got, want []ExpectCause
		match     bool
	}{
		{"none", []ExpectCause{}, nil, true},
		{"same order", []ExpectCause{a, b}, []ExpectCause{a, b}, true},
		{"any order", []ExpectCause{b, a}, []ExpectCause{a, b}, true},
		{"reason not required", []ExpectCause{b}, []ExpectCause{{Code: "CB900", Step: 7, Confidence: "possible"}}, true},
		{"reason differs", []ExpectCause{b}, []ExpectCause{{Code: "CB900", Step: 7, Confidence: "possible", Reason: "unmodelled-input"}}, false},
		{"extra cause", []ExpectCause{a, b}, []ExpectCause{a}, false},
		{"missing cause", []ExpectCause{a}, []ExpectCause{a, b}, false},
		{"duplicate wanted once", []ExpectCause{a, b}, []ExpectCause{a, a}, false},
		{"confidence differs", []ExpectCause{a}, []ExpectCause{{Code: "CB001", Step: 5, Confidence: "possible"}}, false},
		{"step differs", []ExpectCause{a}, []ExpectCause{{Code: "CB001", Step: 4, Confidence: "likely"}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := causesMatch(tt.got, tt.want); got != tt.match {
				t.Errorf("causesMatch = %t, want %t", got, tt.match)
			}
		})
	}
}

func TestSyncBufferIsNotReaderFrom(t *testing.T) {
	// os/exec copies a non-file stdout with io.Copy; a bytes.Buffer's
	// ReadFrom truncates what another goroutine wrote meanwhile.
	var w any = &syncBuffer{}
	if _, ok := w.(interface {
		ReadFrom(r io.Reader) (int64, error)
	}); ok {
		t.Error("syncBuffer implements io.ReaderFrom")
	}
}
