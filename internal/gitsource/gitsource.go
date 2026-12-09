// Package gitsource reads the commit, ref and dirty state of the build
// context's git working tree for the report's build.source.
package gitsource

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"

	"github.com/omerozkilic/cacheblame/pkg/report"
)

// Read describes the git working tree that contains dir. run executes git
// in dir with the given arguments and returns its stdout (see RunGit).
//
// It runs `git rev-parse HEAD`, `git symbolic-ref -q HEAD` (no ref on a
// detached HEAD) and `git status --porcelain` (any output means dirty). When
// git is missing, dir is not in a repository, the repository has no commit
// yet or the dirty state cannot be read, Read returns nil, nil: the source is
// simply unknown. Only a cancelled ctx is an error.
func Read(ctx context.Context, dir string, run func(ctx context.Context, dir string, args ...string) ([]byte, error)) (*report.Source, error) {
	head, err := run(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return nil, ctx.Err()
	}
	src := &report.Source{VCS: "git", Commit: strings.TrimSpace(string(head))}
	if ref, err := run(ctx, dir, "symbolic-ref", "-q", "HEAD"); err == nil {
		src.Ref = strings.TrimSpace(string(ref))
	} else if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	status, err := run(ctx, dir, "status", "--porcelain")
	if err != nil {
		return nil, ctx.Err()
	}
	src.Dirty = len(bytes.TrimSpace(status)) > 0
	return src, nil
}

// RunGit runs `git -C dir args...` and returns its stdout. It sets
// GIT_OPTIONAL_LOCKS=0 so that `git status` never takes the index lock of a
// repository the user may be working in.
func RunGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...) // #nosec G204 -- fixed git subcommands
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	return cmd.Output()
}
