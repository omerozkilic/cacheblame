package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/internal/testutil/fakebuildx"
	"github.com/omerozkilic/cacheblame/pkg/buildx"
)

// execRunner is a fakebuildx.Runner whose Stream hands the build's stdout
// writer to the replay as os/exec does to docker: unless it is an *os.File,
// a pipe whose reading end is copied to the writer by another goroutine
// (io.Copy, which uses the writer's ReadFrom when it has one), while the
// stderr callback runs on the caller's goroutine.
type execRunner struct {
	*fakebuildx.Runner
}

func (r execRunner) Stream(ctx context.Context, args, env []string, stdout io.Writer, stderrLine func([]byte)) (int, error) {
	if _, ok := stdout.(*os.File); ok {
		return r.Runner.Stream(ctx, args, env, stdout, stderrLine)
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		return -1, err
	}
	copied := make(chan error, 1)
	go func() {
		_, err := io.Copy(stdout, pr)
		_ = pr.Close()
		copied <- err
	}()
	code, err := r.Runner.Stream(ctx, args, env, pw, stderrLine)
	_ = pw.Close()
	if cerr := <-copied; err == nil && cerr != nil {
		return -1, cerr
	}
	return code, err
}

// TestBuildProgressSurvivesInMemoryStderr: buildx's stdout goes to the
// stderr writer, which the progress renderer writes to from another
// goroutine. With an in-memory writer (an io.ReaderFrom), os/exec's copy
// must neither race with the progress nor drop it.
func TestBuildProgressSurvivesInMemoryStderr(t *testing.T) {
	e := newBuildEnv(t, "mstage-docker", "b1")
	e.runner.Stdout = []byte("buildx-stdout-line\n")
	d := e.deps()
	d.newRunner = func() (buildx.Runner, error) { return execRunner{e.runner}, nil }
	var out, errOut bytes.Buffer
	code := runWithDeps(fixedInfo, append([]string{"build", "--redact", "on"}, fixtureArgs...), &out, &errOut, d)
	if code != 0 {
		t.Fatalf("exit = %d (stderr %q)", code, errOut.String())
	}
	got := errOut.String()
	for _, want := range []string{"buildx-stdout-line", "#1 ", "DONE"} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr lacks %q:\n%s", want, got)
		}
	}
}
