package buildxexec

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/buildx"
)

func collect(lines *[]string) func([]byte) {
	return func(b []byte) { *lines = append(*lines, string(b)) }
}

func TestStreamSplitsStderrLines(t *testing.T) {
	r := helperRunner(t)
	fixture := filepath.Join("testdata", "fail.rawjson")
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	code, err := r.Stream(context.Background(), helperArgs("replay", fixture, "0"), nil, io.Discard, collect(&lines))
	if err != nil || code != 0 {
		t.Fatalf("Stream = %d, %v", code, err)
	}
	want := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != len(want) {
		t.Fatalf("got %d lines, want %d", len(lines), len(want))
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Errorf("line %d = %q, want %q", i, lines[i], want[i])
		}
	}
}

func TestStreamLongAndUnterminatedLines(t *testing.T) {
	r := helperRunner(t)
	var lines []string
	const n = 1 << 20 // longer than bufio.Scanner's default limit
	code, err := r.Stream(context.Background(), helperArgs("longline", "1048576"), nil, io.Discard, collect(&lines))
	if err != nil || code != 0 {
		t.Fatalf("Stream = %d, %v", code, err)
	}
	if len(lines) != 2 || len(lines[0]) != n || strings.Trim(lines[0], "x") != "" || lines[1] != "last" {
		t.Fatalf("got %d lines (len %v), want a %d-byte line without CR and %q", len(lines), lens(lines), n, "last")
	}
}

func lens(ss []string) []int {
	var out []int
	for _, s := range ss {
		out = append(out, len(s))
	}
	return out
}

func TestStreamDoesNotRetainLineBuffers(t *testing.T) {
	r := helperRunner(t)
	var kept [][]byte
	_, err := r.Stream(context.Background(), helperArgs("stdout", "", "a\nb\nc\n"), nil, io.Discard, func(b []byte) { kept = append(kept, b) })
	if err != nil {
		t.Fatal(err)
	}
	if got := string(bytes.Join(kept, []byte(","))); got != "a,b,c" {
		t.Fatalf("kept lines = %q, want %q", got, "a,b,c")
	}
}

func TestStreamPassesStdout(t *testing.T) {
	r := helperRunner(t)
	var out bytes.Buffer
	code, err := r.Stream(context.Background(), helperArgs("stdout", "image-output"), nil, &out, func([]byte) {})
	if err != nil || code != 0 {
		t.Fatalf("Stream = %d, %v", code, err)
	}
	if out.String() != "image-output" {
		t.Errorf("stdout = %q", out.String())
	}

	r.Stdin = strings.NewReader("context-tar")
	out.Reset()
	if _, err := r.Stream(context.Background(), helperArgs("cat"), nil, &out, func([]byte) {}); err != nil {
		t.Fatal(err)
	}
	if out.String() != "context-tar" {
		t.Errorf("stdin passthrough = %q", out.String())
	}

	out.Reset()
	if _, err := r.Stream(context.Background(), helperArgs("env", "CB_EXTRA"), []string{"CB_EXTRA=on"}, &out, func([]byte) {}); err != nil {
		t.Fatal(err)
	}
	if out.String() != "on" {
		t.Errorf("extra env = %q", out.String())
	}
}

func TestStreamExitCode(t *testing.T) {
	r := helperRunner(t)
	fixture := filepath.Join("testdata", "fail.rawjson")
	for _, want := range []int{125, 1} {
		code, err := r.Stream(context.Background(), helperArgs("replay", fixture, strconv.Itoa(want)), nil, io.Discard, func([]byte) {})
		if err != nil {
			t.Errorf("exit %d: err = %v, want nil", want, err)
		}
		if code != want {
			t.Errorf("code = %d, want %d", code, want)
		}
	}
}

func TestStreamStartFailure(t *testing.T) {
	r := &Runner{Docker: filepath.Join(t.TempDir(), "no-docker")}
	if _, err := r.Stream(context.Background(), []string{"buildx", "build"}, nil, io.Discard, func([]byte) {}); err == nil {
		t.Fatal("Stream with a missing binary: err = nil")
	}
}

func testForwarding(t *testing.T, sig os.Signal, wantCode int) {
	if runtime.GOOS == "windows" {
		t.Skip("signals cannot be sent to a process on Windows")
	}
	r := helperRunner(t)
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	var lines []string
	code, err := r.Stream(context.Background(), helperArgs("wait-signal"), nil, io.Discard, func(b []byte) {
		lines = append(lines, string(b))
		if string(b) == "ready" {
			// The test process gets the signal, as from a terminal or CI
			// runner; the Runner must forward it to the child.
			once.Do(func() { _ = self.Signal(sig) })
		}
	})
	if !errors.Is(err, ErrInterrupted) {
		t.Fatalf("err = %v, want ErrInterrupted (stderr %q)", err, lines)
	}
	var ie *InterruptError
	if !errors.As(err, &ie) || ie.Signal != sig {
		t.Fatalf("err = %#v, want an *InterruptError carrying %v", err, sig)
	}
	if ie.ExitCode() != wantCode {
		t.Errorf("ExitCode() = %d, want %d", ie.ExitCode(), wantCode)
	}
	if code != wantCode {
		t.Errorf("child exit = %d, want %d (stderr %q)", code, wantCode, lines)
	}
}

func TestStreamForwardsSIGINT(t *testing.T) { testForwarding(t, os.Interrupt, 130) }

func TestStreamForwardsSIGTERM(t *testing.T) { testForwarding(t, syscall.SIGTERM, 143) }

func TestInterruptErrorExitCode(t *testing.T) {
	for _, tc := range []struct {
		sig  os.Signal
		want int
	}{{os.Interrupt, 130}, {syscall.SIGTERM, 143}} {
		e := &InterruptError{Signal: tc.sig}
		if e.ExitCode() != tc.want {
			t.Errorf("%v: ExitCode() = %d, want %d", tc.sig, e.ExitCode(), tc.want)
		}
		if !errors.Is(e, ErrInterrupted) {
			t.Errorf("%v: errors.Is(ErrInterrupted) = false", tc.sig)
		}
		if e.Error() == "" {
			t.Errorf("%v: empty message", tc.sig)
		}
	}
	if errors.Is(errors.New("other"), ErrInterrupted) {
		t.Error("an unrelated error matches ErrInterrupted")
	}
}

func TestOutput(t *testing.T) {
	r := helperRunner(t)
	stdout, stderr, err := r.Output(context.Background(), helperArgs("stdout", "v0.39.0", "warn"))
	if err != nil {
		t.Fatal(err)
	}
	if string(stdout) != "v0.39.0" || string(stderr) != "warn" {
		t.Errorf("Output = %q, %q", stdout, stderr)
	}

	_, _, err = r.Output(context.Background(), helperArgs("replay", filepath.Join("testdata", "fail.rawjson"), "1"))
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("Output on exit 1: err = %v, want an *exec.ExitError with code 1", err)
	}
}

func TestNewWithoutDocker(t *testing.T) {
	_, err := New(func(string) (string, error) { return "", exec.ErrNotFound })
	if !errors.Is(err, ErrDockerNotFound) {
		t.Fatalf("err = %v, want ErrDockerNotFound", err)
	}
	if !strings.Contains(err.Error(), "docker not found in PATH") {
		t.Errorf("message = %q", err.Error())
	}
}

func TestNew(t *testing.T) {
	var asked string
	r, err := New(func(name string) (string, error) { asked = name; return "/opt/bin/docker", nil })
	if err != nil {
		t.Fatal(err)
	}
	if asked != "docker" || r.Docker != "/opt/bin/docker" || r.Stdin != os.Stdin {
		t.Errorf("New = %+v (looked up %q)", r, asked)
	}
}

// fakeOutput is a buildx.Runner that answers Output from fixed text.
type fakeOutput struct {
	stdout, stderr string
	err            error
	args           []string
}

func (f *fakeOutput) Output(_ context.Context, args []string) ([]byte, []byte, error) {
	f.args = args
	return []byte(f.stdout), []byte(f.stderr), f.err
}

func (f *fakeOutput) Stream(context.Context, []string, []string, io.Writer, func([]byte)) (int, error) {
	return 0, errors.New("not used")
}

const inspectRunning = `Name:          default
Driver:        docker
Last Activity: 2026-12-08 22:51:59 +0000 UTC

Nodes:
Name:             default
Endpoint:         default
Status:           running
BuildKit version: v0.34.2
`

const inspectDaemonDown = `Name:          default
Driver:
Last Activity: 2026-12-08 22:51:59 +0000 UTC
Error:         Cannot connect to the Docker daemon at tcp://docker.invalid:2376. Is the docker daemon running?
`

const inspectStopped = `Name:          cb-builder
Driver:        docker-container
Last Activity: 2026-12-09 09:50:08 +0000 UTC

Nodes:
Name:                  cb-builder0
Endpoint:              tcp://docker.invalid:2376
Status:                stopped
`

func TestInspect(t *testing.T) {
	f := &fakeOutput{stdout: inspectRunning}
	info, err := Inspect(context.Background(), f, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := (buildx.BuilderInfo{Name: "default", Driver: "docker", Node: "default", BuildKitVersion: "v0.34.2"}); info != want {
		t.Errorf("info = %+v, want %+v", info, want)
	}
	if strings.Join(f.args, " ") != "buildx inspect" {
		t.Errorf("args = %q", f.args)
	}

	f = &fakeOutput{stdout: inspectStopped}
	info, err = Inspect(context.Background(), f, "cb-builder")
	if err != nil {
		t.Fatalf("stopped builder: %v (the build boots it)", err)
	}
	if info.Driver != "docker-container" || info.BuildKitVersion != "" {
		t.Errorf("stopped builder info = %+v", info)
	}
	if strings.Join(f.args, " ") != "buildx inspect cb-builder" {
		t.Errorf("args = %q", f.args)
	}
}

func TestInspectDaemonUnreachable(t *testing.T) {
	for name, f := range map[string]*fakeOutput{
		"exit 0": {stdout: inspectDaemonDown},
		"exit 1": {stdout: inspectDaemonDown, err: errors.New("exit status 1")},
	} {
		_, err := Inspect(context.Background(), f, "")
		if !errors.Is(err, ErrDaemonUnreachable) {
			t.Errorf("%s: err = %v, want ErrDaemonUnreachable", name, err)
			continue
		}
		if !strings.Contains(err.Error(), `"default"`) || !strings.Contains(err.Error(), "Cannot connect to the Docker daemon") {
			t.Errorf("%s: message = %q, want the builder name and buildx's reason", name, err)
		}
	}
}

func TestInspectFailure(t *testing.T) {
	f := &fakeOutput{stderr: "ERROR: no builder \"nope\" found\n", err: errors.New("exit status 1")}
	_, err := Inspect(context.Background(), f, "nope")
	if err == nil || errors.Is(err, ErrDaemonUnreachable) {
		t.Fatalf("err = %v, want a plain inspect error", err)
	}
	if !strings.Contains(err.Error(), `no builder "nope" found`) {
		t.Errorf("message = %q, want buildx's stderr", err)
	}
}
