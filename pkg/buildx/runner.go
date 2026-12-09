package buildx

import (
	"context"
	"io"
)

// Runner runs `docker` with the given arguments. It is implemented by
// internal/buildxexec and by test fakes; this package never starts processes.
type Runner interface {
	// Output runs docker to completion and returns what it wrote.
	Output(ctx context.Context, args []string) (stdout, stderr []byte, err error)
	// Stream runs docker with extra environment entries ("KEY=value"),
	// copies its stdout to stdout and hands each stderr line to stderrLine.
	// err reports a failure to run docker; a non-zero exit is exitCode.
	Stream(ctx context.Context, args []string, env []string, stdout io.Writer, stderrLine func(line []byte)) (exitCode int, err error)
}
