package buildxexec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/omerozkilic/cacheblame/pkg/buildx"
)

var (
	// ErrDockerNotFound is returned by New when there is no docker
	// executable in PATH. The CLI exits 1.
	ErrDockerNotFound = errors.New("docker not found in PATH")
	// ErrDaemonUnreachable is returned by Inspect when buildx cannot reach
	// the builder's Docker daemon. The CLI exits 1 before the build.
	ErrDaemonUnreachable = errors.New("cannot reach the Docker daemon")
	// ErrInterrupted matches (errors.Is) every *InterruptError.
	ErrInterrupted = &InterruptError{}
)

// waitDelay bounds how long Wait waits for docker's output pipes after it
// exits or ctx is done (a grandchild may hold them open).
const waitDelay = 10 * time.Second

// InterruptError reports that cacheblame received Signal while docker ran.
// The signal was forwarded and docker was waited for.
type InterruptError struct {
	Signal os.Signal
}

func (e *InterruptError) Error() string {
	if e.Signal == nil {
		return "interrupted"
	}
	return "interrupted by " + e.Signal.String()
}

// Is makes errors.Is(err, ErrInterrupted) true for any *InterruptError.
func (e *InterruptError) Is(target error) bool {
	_, ok := target.(*InterruptError)
	return ok
}

// ExitCode is the conventional exit status for the signal: 128 + its
// number, so 130 for SIGINT and 143 for SIGTERM (ADR-0017).
func (e *InterruptError) ExitCode() int {
	if s, ok := e.Signal.(syscall.Signal); ok && s > 0 {
		return 128 + int(s)
	}
	return 128 + int(syscall.SIGINT)
}

// Runner runs docker. It implements buildx.Runner.
type Runner struct {
	Docker string    // path to the docker executable (LookPath result)
	Stdin  io.Reader // stdin for Stream; nil means the null device
}

var _ buildx.Runner = (*Runner)(nil)

// New finds docker with lookPath (exec.LookPath in production) and returns
// a Runner whose Stream inherits os.Stdin.
func New(lookPath func(string) (string, error)) (*Runner, error) {
	path, err := lookPath("docker")
	if errors.Is(err, exec.ErrNotFound) {
		return nil, fmt.Errorf("%w; cacheblame needs Docker with the buildx plugin", ErrDockerNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("looking up docker: %w", err)
	}
	return &Runner{Docker: path, Stdin: os.Stdin}, nil
}

// Output runs docker with args to completion and returns its stdout and
// stderr. A non-zero exit is an error wrapping *exec.ExitError.
func (r *Runner) Output(ctx context.Context, args []string) ([]byte, []byte, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, r.Docker, args...) // #nosec G204 -- runs docker, args are the user's own
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = waitDelay
	if err := cmd.Run(); err != nil {
		return stdout.Bytes(), stderr.Bytes(), fmt.Errorf("%s: %w", describe(args), err)
	}
	return stdout.Bytes(), stderr.Bytes(), nil
}

// Stream runs docker with args and extra environment entries, copies its
// stdout to stdout and calls stderrLine with each stderr line (without the
// line ending; the slice is the callee's to keep). Calls come from one
// goroutine at a time, the last one before Stream returns.
//
// A non-zero exit is reported as exitCode with a nil error. When cacheblame
// receives SIGINT or SIGTERM while docker runs, the signal is forwarded to
// docker (on Windows docker is killed, best effort), docker is waited for,
// and the error is an *InterruptError (errors.Is ErrInterrupted).
func (r *Runner) Stream(ctx context.Context, args, env []string, stdout io.Writer, stderrLine func(line []byte)) (exitCode int, err error) {
	lines := &lineWriter{fn: stderrLine}
	cmd := exec.CommandContext(ctx, r.Docker, args...) // #nosec G204 -- runs docker, args are the user's own
	cmd.Stdin = r.Stdin
	cmd.Stdout = stdout
	cmd.Stderr = lines
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	cmd.WaitDelay = waitDelay

	// Listen before starting docker so that no signal is missed.
	sigs := make(chan os.Signal, len(forwardedSignals))
	signal.Notify(sigs, forwardedSignals...)
	defer signal.Stop(sigs)

	if err := cmd.Start(); err != nil {
		return -1, fmt.Errorf("starting %s: %w", describe(args), err)
	}
	done := make(chan struct{})
	first := make(chan os.Signal, 1)
	go func() {
		var got os.Signal
		defer func() { first <- got }()
		for {
			select {
			case s := <-sigs:
				if got == nil {
					got = s
				}
				_ = forward(cmd.Process, s) // fails only once docker has exited
			case <-done:
				return
			}
		}
	}()
	waitErr := cmd.Wait()
	close(done)
	got := <-first
	signal.Stop(sigs)
	if got == nil {
		select {
		case got = <-sigs: // arrived as docker exited
		default:
		}
	}
	lines.flush()

	exitCode = -1
	if cmd.ProcessState != nil {
		exitCode = exitStatus(cmd.ProcessState)
	}
	var exitErr *exec.ExitError
	switch {
	case got != nil:
		return exitCode, &InterruptError{Signal: got}
	case ctx.Err() != nil:
		return exitCode, ctx.Err()
	case waitErr == nil, errors.As(waitErr, &exitErr):
		return exitCode, nil
	}
	return exitCode, fmt.Errorf("running %s: %w", describe(args), waitErr)
}

// describe names the docker subcommand without its flags or operands, which
// may carry build-arg values.
func describe(args []string) string {
	words := []string{"docker"}
	for _, a := range args {
		if len(words) == 4 || a == "" || strings.HasPrefix(a, "-") || strings.ContainsAny(a, "=:/\\ ") {
			break
		}
		words = append(words, a)
	}
	return strings.Join(words, " ")
}

// lineWriter splits what it is written into lines.
type lineWriter struct {
	fn  func([]byte)
	buf []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			w.buf = append(w.buf, p...)
			return n, nil
		}
		if len(w.buf) == 0 {
			w.emit(p[:i])
		} else {
			w.buf = append(w.buf, p[:i]...)
			w.emit(w.buf)
			w.buf = w.buf[:0]
		}
		p = p[i+1:]
	}
}

// flush emits a last line that has no line ending.
func (w *lineWriter) flush() {
	if len(w.buf) > 0 {
		w.emit(w.buf)
	}
	w.buf = nil
}

func (w *lineWriter) emit(line []byte) {
	w.fn(bytes.Clone(bytes.TrimSuffix(line, []byte("\r"))))
}

// Inspect runs `docker buildx inspect [builder]` and parses it. A builder
// without a driver means buildx could not reach the Docker daemon: the
// error wraps ErrDaemonUnreachable and carries buildx's reason. A stopped
// builder (no BuildKit version) is not an error: the build boots it.
func Inspect(ctx context.Context, r buildx.Runner, builder string) (buildx.BuilderInfo, error) {
	args := []string{"buildx", "inspect"}
	if builder != "" {
		args = append(args, builder)
	}
	stdout, stderr, runErr := r.Output(ctx, args)
	if ctx.Err() != nil {
		return buildx.BuilderInfo{}, ctx.Err()
	}
	info, err := buildx.ParseInspect(string(stdout))
	switch {
	case err == nil && info.Driver == "":
		return buildx.BuilderInfo{}, fmt.Errorf("%w: builder %q: %s", ErrDaemonUnreachable, info.Name, inspectReason(stdout))
	case err == nil && runErr == nil:
		return info, nil
	case runErr != nil:
		err = runErr
	}
	if msg := firstLine(stderr); msg != "" {
		return buildx.BuilderInfo{}, fmt.Errorf("docker buildx inspect: %s", msg)
	}
	return buildx.BuilderInfo{}, fmt.Errorf("docker buildx inspect: %w", err)
}

// inspectReason returns the "Error:" field of inspect output.
func inspectReason(out []byte) string {
	for _, line := range strings.Split(string(out), "\n") {
		if v, ok := strings.CutPrefix(line, "Error:"); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return "is the Docker daemon running?"
}

func firstLine(b []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	return strings.TrimSpace(line)
}
