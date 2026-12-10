package scenario

import (
	"bytes"
	"compress/gzip"
	crand "crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/omerozkilic/cacheblame/internal/cli"
	"github.com/omerozkilic/cacheblame/internal/testutil/golden"
	"github.com/omerozkilic/cacheblame/internal/testutil/reportschema"
	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
)

// BuildScenario is the content of a build scenario's scenario.json: steps
// that build a project against real BuildKit, change it and build or
// explain it again, and the causes the report of the expect step holds.
type BuildScenario struct {
	Description  string        `json:"description"`
	Steps        []BuildStep   `json:"steps"`
	ExpectCauses []ExpectCause `json:"expectCauses"`
}

// BuildStep is one step of a build scenario. Exactly one of Cacheblame,
// Docker and Mutate is set.
type BuildStep struct {
	// Cacheblame runs cacheblame in process with these arguments.
	Cacheblame []string `json:"cacheblame,omitempty"`
	// Docker runs the docker CLI with these arguments, e.g. a plain
	// "buildx build" or "buildx prune".
	Docker []string `json:"docker,omitempty"`
	// Mutate changes the project.
	Mutate []Mutation `json:"mutate,omitempty"`
	// ExitCode is the exit code a cacheblame or docker step must return.
	ExitCode int `json:"exitCode,omitempty"`
	// Expect marks the cacheblame step whose JSON report is checked
	// against expectCauses and expected.json; exactly one step has it.
	Expect bool `json:"expect,omitempty"`
}

// Mutation is one change to the project. Path and To are slash-separated
// and relative to the project.
type Mutation struct {
	Op      string `json:"op"`                // write, append, remove, rename, chmod, mkdir, symlink
	Path    string `json:"path"`              // the file or directory changed
	Content string `json:"content,omitempty"` // write, append
	To      string `json:"to,omitempty"`      // rename: the new path; symlink: the link target
	Mode    string `json:"mode,omitempty"`    // chmod: octal, e.g. "0755"
}

// ExpectCause is a cause the expect step's report must hold. The report
// must hold exactly the listed causes.
type ExpectCause struct {
	Code       string `json:"code"`
	Step       int    `json:"step"`
	Confidence string `json:"confidence"`
	// Reason, when set, is the cause's evidence.reason (CB900).
	Reason string `json:"reason,omitempty"`
}

// projectDir is the directory of a build scenario that holds the build
// context; it is copied to a temporary directory before the first step.
const projectDir = "project"

// Placeholders in project files, arguments and mutations.
const (
	nonceToken    = "@NONCE@"
	sentinelToken = "@SENTINEL@"
	// sentinelArg is the build argument every build step passes, so that
	// the runner can check that its value never leaks.
	sentinelArg = "CB_SENTINEL"
)

var (
	buildScenarioName = regexp.MustCompile(`^(CB[0-9]{3})-[a-z0-9]+(-[a-z0-9]+)*$`)
	causeCode         = regexp.MustCompile(`^CB[0-9]{3}$`)
	octalMode         = regexp.MustCompile(`^0?[0-7]{3,4}$`)
	sentinelUse       = regexp.MustCompile(`\$\{?` + sentinelArg + `\b`)
)

// Mutation operations.
var mutationOps = []string{"write", "append", "remove", "rename", "chmod", "mkdir", "symlink"}

// Confidence levels a cause may have.
var confidences = []string{"likely", "possible"}

// LoadBuildScenario reads and checks the build scenario in dir: its name,
// scenario.json (unknown fields are rejected), the steps and the project's
// Dockerfiles. Every stage built from an image must start with
// "RUN echo @NONCE@", so its cache records belong to this run of this
// scenario only; one stage declares ARG CB_SENTINEL and uses it in a RUN,
// and every build step passes --build-arg CB_SENTINEL=@SENTINEL@.
func LoadBuildScenario(dir string) (*BuildScenario, error) {
	name := filepath.Base(dir)
	fail := func(format string, args ...any) (*BuildScenario, error) {
		return nil, fmt.Errorf("scenario %s: %s", name, fmt.Sprintf(format, args...))
	}
	if !buildScenarioName.MatchString(name) {
		return fail("the name must be <CODE>-<kebab-description>")
	}
	data, err := os.ReadFile(filepath.Join(dir, scenarioFile)) //nolint:gosec // dir is chosen by the calling test
	if err != nil {
		return fail("%v", err)
	}
	var sc BuildScenario
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&sc); err != nil {
		return fail("%s: %v", scenarioFile, err)
	}
	if err := sc.check(); err != nil {
		return fail("%s: %v", scenarioFile, err)
	}
	if err := checkDockerfiles(filepath.Join(dir, projectDir)); err != nil {
		return fail("%v", err)
	}
	return &sc, nil
}

// check validates the description, steps and expected causes.
func (sc *BuildScenario) check() error {
	if strings.TrimSpace(sc.Description) == "" {
		return errors.New("description is empty")
	}
	expects := 0
	for i, st := range sc.Steps {
		if err := st.check(); err != nil {
			return fmt.Errorf("step %d: %w", i+1, err)
		}
		if st.Expect {
			expects++
		}
	}
	if expects != 1 {
		return fmt.Errorf("exactly one step must have \"expect\": true, found %d", expects)
	}
	for i, c := range sc.ExpectCauses {
		if !causeCode.MatchString(c.Code) || c.Step < 1 || !slices.Contains(confidences, c.Confidence) {
			return fmt.Errorf("expectCauses[%d]: want a code CBnnn, a step >= 1 and a confidence %v", i, confidences)
		}
	}
	return nil
}

// check validates one step.
func (st BuildStep) check() error {
	kinds := 0
	for _, set := range []bool{st.Cacheblame != nil, st.Docker != nil, st.Mutate != nil} {
		if set {
			kinds++
		}
	}
	if kinds != 1 {
		return errors.New("a step has exactly one of cacheblame, docker and mutate")
	}
	switch {
	case st.Mutate != nil:
		if st.ExitCode != 0 || st.Expect {
			return errors.New("a mutate step has no exitCode and no expect")
		}
		for _, m := range st.Mutate {
			if err := m.check(); err != nil {
				return err
			}
		}
	case st.Docker != nil:
		if st.Expect {
			return errors.New("only a cacheblame step can be the expect step")
		}
		if isDockerBuild(st.Docker) && !passesSentinel(st.Docker) {
			return fmt.Errorf("a build step must pass --build-arg %s=%s", sentinelArg, sentinelToken)
		}
	default:
		if st.Expect && !isJSON(st.Cacheblame) {
			return errors.New("the expect step must write a JSON report (--format json)")
		}
		if len(st.Cacheblame) > 0 && st.Cacheblame[0] == "build" && !passesSentinel(st.Cacheblame) {
			return fmt.Errorf("a build step must pass --build-arg %s=%s", sentinelArg, sentinelToken)
		}
	}
	return nil
}

// isDockerBuild reports whether docker arguments run a build.
func isDockerBuild(args []string) bool {
	return len(args) >= 2 && args[0] == "buildx" && (args[1] == "build" || args[1] == "b")
}

// passesSentinel reports whether args pass the sentinel build argument.
func passesSentinel(args []string) bool {
	want := sentinelArg + "=" + sentinelToken
	for i, a := range args {
		if a == "--build-arg="+want || a == "--build-arg" && i+1 < len(args) && args[i+1] == want {
			return true
		}
	}
	return false
}

// check validates one mutation.
func (m Mutation) check() error {
	if !slices.Contains(mutationOps, m.Op) {
		return fmt.Errorf("mutate: op %q is not one of %v", m.Op, mutationOps)
	}
	if !localPath(m.Path) {
		return fmt.Errorf("mutate %s: path %q must be relative and inside the project", m.Op, m.Path)
	}
	switch m.Op {
	case "rename":
		if !localPath(m.To) {
			return fmt.Errorf("mutate rename: to %q must be relative and inside the project", m.To)
		}
	case "symlink":
		if m.To == "" {
			return errors.New("mutate symlink: to (the link target) is empty")
		}
	case "chmod":
		if !octalMode.MatchString(m.Mode) {
			return fmt.Errorf("mutate chmod: mode %q is not octal", m.Mode)
		}
	}
	return nil
}

// localPath reports whether p is a slash-separated path inside the project.
func localPath(p string) bool {
	return p != "" && !strings.Contains(p, `\`) && filepath.IsLocal(filepath.FromSlash(p)) && path.Clean(p) != "."
}

// checkDockerfiles checks every Dockerfile of the project: each stage
// built from an image starts with RUN echo @NONCE@, and some stage
// declares the sentinel ARG and uses it in a RUN.
func checkDockerfiles(project string) error {
	found, sentinel := 0, false
	err := filepath.WalkDir(project, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !isDockerfileName(d.Name()) {
			return err
		}
		found++
		src, err := os.ReadFile(p) //nolint:gosec // p lies inside the scenario directory
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(project, p)
		f, err := dockerfile.Parse(filepath.ToSlash(rel), src)
		if err != nil {
			return err
		}
		for _, s := range f.Stages {
			if s.Base.Kind != dockerfile.BaseImage {
				continue
			}
			if len(s.Instructions) == 0 || s.Instructions[0].Original != "RUN echo "+nonceToken {
				return fmt.Errorf("%s:%d: the stage must start with RUN echo %s", rel, s.Location.StartLine, nonceToken)
			}
		}
		sentinel = sentinel || usesSentinel(f)
		return nil
	})
	switch {
	case err != nil:
		return err
	case found == 0:
		return fmt.Errorf("%s/ has no Dockerfile", projectDir)
	case !sentinel:
		return fmt.Errorf("no stage declares ARG %s and uses it in a RUN", sentinelArg)
	}
	return nil
}

// isDockerfileName reports whether a file name is a Dockerfile.
func isDockerfileName(name string) bool {
	return name == "Dockerfile" || strings.HasPrefix(name, "Dockerfile.") || strings.HasSuffix(name, ".Dockerfile")
}

// usesSentinel reports whether a stage of f declares the sentinel ARG and
// a later RUN of that stage uses it.
func usesSentinel(f *dockerfile.File) bool {
	for _, s := range f.Stages {
		declared := false
		for _, in := range s.Instructions {
			switch {
			case in.Kind == "ARG":
				declared = declared || slices.ContainsFunc(in.Args, func(a dockerfile.Arg) bool { return a.Name == sentinelArg })
			case in.Kind == "RUN" && declared && in.Run != nil && sentinelUse.MatchString(in.Run.Command):
				return true
			}
		}
	}
	return false
}

// placeholders are the values of @NONCE@ and @SENTINEL@ for one run of a
// scenario.
type placeholders struct {
	nonce    string // <random>-<scenario name>
	sentinel string // cbsentinel-<random>
}

// newPlaceholders returns fresh random placeholder values for scenario name.
func newPlaceholders(name string) (placeholders, error) {
	var b [16]byte
	if _, err := crand.Read(b[:]); err != nil {
		return placeholders{}, err
	}
	return placeholders{
		nonce:    hex.EncodeToString(b[:6]) + "-" + name,
		sentinel: "cbsentinel-" + hex.EncodeToString(b[6:]),
	}, nil
}

// substitute replaces the placeholders in s.
func (p placeholders) substitute(s string) string {
	return strings.NewReplacer(nonceToken, p.nonce, sentinelToken, p.sentinel).Replace(s)
}

// substituteAll replaces the placeholders in every element of args.
func (p placeholders) substituteAll(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = p.substitute(a)
	}
	return out
}

// RunBuild runs the build scenario in dir (an absolute path) against the
// docker buildx builder of the environment (BUILDX_BUILDER or the current
// one). It copies the project to a temporary directory with the
// placeholders replaced, points the state, cache and store directories at
// temporary directories, sets CI=true and runs the steps in order, checking
// each exit code. The expect step's report must hold exactly the expected
// causes, validate against the report schema and, normalized, equal
// expected.json. The sentinel must appear in no output of cacheblame and in
// no file it wrote. RunBuild changes the working directory and the
// environment, so scenarios cannot run in parallel.
func RunBuild(t *testing.T, dir string) {
	t.Helper()
	sc, err := LoadBuildScenario(dir)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(dir)
	ph, err := newPlaceholders(name)
	if err != nil {
		t.Fatal(err)
	}

	work := filepath.Join(t.TempDir(), name)
	if err := copyScenario(filepath.Join(dir, projectDir), work); err != nil {
		t.Fatal(err)
	}
	if err := substituteFiles(work, ph); err != nil {
		t.Fatal(err)
	}
	written := []string{t.TempDir(), t.TempDir(), t.TempDir()}
	t.Setenv("XDG_STATE_HOME", written[0])
	t.Setenv("XDG_CACHE_HOME", written[1])
	t.Setenv("CACHEBLAME_STORE", written[2])
	t.Setenv("CI", "true")
	t.Chdir(work)

	for i, st := range sc.Steps {
		label := fmt.Sprintf("step %d", i+1)
		switch {
		case st.Mutate != nil:
			if err := mutate(work, st.Mutate, ph); err != nil {
				t.Fatalf("%s: %v", label, err)
			}
		case st.Docker != nil:
			runDocker(t, label, work, ph.substituteAll(st.Docker), st.ExitCode)
		default:
			stdout := runCacheblame(t, label, ph.substituteAll(st.Cacheblame), st.ExitCode, ph.sentinel)
			if st.Expect {
				checkReport(t, dir, sc.ExpectCauses, stdout, ph.nonce)
			}
		}
	}

	for _, d := range written {
		found, err := filesContaining(d, ph.sentinel)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range found {
			t.Errorf("the build-arg sentinel appears in %s, which cacheblame wrote", f)
		}
	}
}

// runCacheblame runs cacheblame in process and returns its stdout. The
// exit code must be want, and neither stdout nor stderr may contain the
// sentinel.
func runCacheblame(t *testing.T, label string, args []string, want int, sentinel string) []byte {
	t.Helper()
	var stdout, stderr syncBuffer
	code := cli.Run(info, args, &stdout, &stderr)
	if code != want {
		t.Fatalf("%s: cacheblame %s: exit = %d, want %d\nstderr:\n%s", label, args[0], code, want, stderr.String())
	}
	if strings.Contains(stdout.String(), sentinel) {
		t.Errorf("%s: cacheblame %s: the build-arg sentinel appears on stdout", label, args[0])
	}
	if strings.Contains(stderr.String(), sentinel) {
		t.Errorf("%s: cacheblame %s: the build-arg sentinel appears on stderr", label, args[0])
	}
	return []byte(stdout.String())
}

// syncBuffer collects output written from several goroutines: cacheblame
// build hands its stderr writer to docker's stdout, which os/exec copies
// in a goroutine of its own while progress is written from another. It is
// deliberately not an io.ReaderFrom, so that os/exec writes through Write.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String returns everything written so far.
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// runDocker runs the docker CLI in dir; the exit code must be want.
func runDocker(t *testing.T, label, dir string, args []string, want int) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "docker", args...) //nolint:gosec // the arguments come from the scenario
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr):
		code = exitErr.ExitCode()
	case err != nil:
		t.Fatalf("%s: docker: %v", label, err)
	}
	if code != want {
		t.Fatalf("%s: docker %s: exit = %d, want %d\n%s", label, strings.Join(args[:min(2, len(args))], " "), code, want, out.String())
	}
}

// checkReport checks the expect step's report: its causes, the report
// schema and the normalized report against expected.json.
func checkReport(t *testing.T, dir string, want []ExpectCause, report []byte, nonce string) {
	t.Helper()
	var r struct {
		Causes []struct {
			ExpectCause
			Evidence struct {
				Reason string `json:"reason"`
			} `json:"evidence"`
		} `json:"causes"`
	}
	if err := json.Unmarshal(report, &r); err != nil {
		t.Fatalf("report: %v\n%s", err, report)
	}
	got := make([]ExpectCause, 0, len(r.Causes))
	for _, c := range r.Causes {
		ec := c.ExpectCause
		ec.Reason = c.Evidence.Reason
		got = append(got, ec)
	}
	if !causesMatch(got, want) {
		t.Errorf("causes = %+v, want %+v", got, want)
	}
	reportschema.Validate(t, report)
	normalized, err := Normalize(report, nonce)
	if err != nil {
		t.Fatal(err)
	}
	golden.Assert(t, filepath.Join(dir, expectedFile), normalized)
}

// causesMatch reports whether got and want hold the same causes in any
// order. A want without a reason matches any reason.
func causesMatch(got, want []ExpectCause) bool {
	if len(got) != len(want) {
		return false
	}
	used := make([]bool, len(got))
	for _, w := range want {
		match := -1
		for i, g := range got {
			if !used[i] && g.Code == w.Code && g.Step == w.Step && g.Confidence == w.Confidence && (w.Reason == "" || g.Reason == w.Reason) {
				match = i
				break
			}
		}
		if match < 0 {
			return false
		}
		used[match] = true
	}
	return true
}

// substituteFiles replaces the placeholders in every regular file under
// root.
func substituteFiles(root string, p placeholders) error {
	return filepath.WalkDir(root, func(fp string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(fp) //nolint:gosec // fp lies inside the temporary project
		if err != nil {
			return err
		}
		if out := p.substitute(string(data)); out != string(data) {
			return os.WriteFile(fp, []byte(out), 0o600) //nolint:gosec // fp lies inside the temporary project
		}
		return nil
	})
}

// mutate applies ms to the project in root.
func mutate(root string, ms []Mutation, p placeholders) error {
	for _, m := range ms {
		target := filepath.Join(root, filepath.FromSlash(m.Path))
		var err error
		switch m.Op {
		case "write":
			if err = os.MkdirAll(filepath.Dir(target), 0o750); err == nil {
				err = os.WriteFile(target, []byte(p.substitute(m.Content)), 0o644) //nolint:gosec // a readable project file
			}
		case "append":
			err = appendFile(target, p.substitute(m.Content))
		case "remove":
			err = os.RemoveAll(target)
		case "rename":
			to := filepath.Join(root, filepath.FromSlash(m.To))
			if err = os.MkdirAll(filepath.Dir(to), 0o750); err == nil {
				err = os.Rename(target, to)
			}
		case "chmod":
			var mode uint64
			if mode, err = strconv.ParseUint(m.Mode, 8, 32); err == nil {
				err = os.Chmod(target, fs.FileMode(mode))
			}
		case "mkdir":
			err = os.MkdirAll(target, 0o755) //nolint:gosec // a readable project directory
		case "symlink":
			err = os.Symlink(filepath.FromSlash(m.To), target)
		default:
			err = fmt.Errorf("unknown op %q", m.Op)
		}
		if err != nil {
			return fmt.Errorf("mutate %s %s: %w", m.Op, m.Path, err)
		}
	}
	return nil
}

// appendFile appends s to the file at name.
func appendFile(name, s string) error {
	f, err := os.OpenFile(name, os.O_APPEND|os.O_WRONLY, 0) //nolint:gosec // name lies inside the temporary project
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, s)
	return errors.Join(err, f.Close())
}

// filesContaining returns the slash-separated paths, relative to root, of
// the files under root that contain s, reading gzip files decompressed.
func filesContaining(root, s string) ([]string, error) {
	var found []string
	err := filepath.WalkDir(root, func(fp string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(fp) //nolint:gosec // fp lies inside a temporary directory
		if err != nil {
			return err
		}
		if bytes.HasPrefix(data, []byte{0x1f, 0x8b}) {
			zr, err := gzip.NewReader(bytes.NewReader(data))
			if err != nil {
				return fmt.Errorf("%s: %w", fp, err)
			}
			if data, err = io.ReadAll(zr); err != nil {
				return fmt.Errorf("%s: %w", fp, err)
			}
		}
		if bytes.Contains(data, []byte(s)) {
			rel, _ := filepath.Rel(root, fp)
			found = append(found, filepath.ToSlash(rel))
		}
		return nil
	})
	return found, err
}
