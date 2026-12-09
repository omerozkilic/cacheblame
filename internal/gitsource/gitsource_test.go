package gitsource

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/report"
)

const commit = "0123456789abcdef0123456789abcdef01234567"

// fakeGit answers git commands from a table keyed by the joined arguments;
// a missing key fails like git does outside a repository.
func fakeGit(t *testing.T, wantDir string, replies map[string]string) func(context.Context, string, ...string) ([]byte, error) {
	return func(_ context.Context, dir string, args ...string) ([]byte, error) {
		if dir != wantDir {
			t.Errorf("git ran in %q, want %q", dir, wantDir)
		}
		out, ok := replies[strings.Join(args, " ")]
		if !ok {
			return nil, errors.New("exit status 128")
		}
		return []byte(out), nil
	}
}

func TestGitSource(t *testing.T) {
	notFound := func(context.Context, string, ...string) ([]byte, error) { return nil, exec.ErrNotFound }
	for _, tc := range []struct {
		name string
		run  func(context.Context, string, ...string) ([]byte, error)
		want *report.Source
	}{
		{
			name: "clean",
			run: fakeGit(t, "ctx", map[string]string{
				"rev-parse HEAD":       commit + "\n",
				"symbolic-ref -q HEAD": "refs/heads/main\n",
				"status --porcelain":   "",
			}),
			want: &report.Source{VCS: "git", Commit: commit, Ref: "refs/heads/main"},
		},
		{
			name: "dirty",
			run: fakeGit(t, "ctx", map[string]string{
				"rev-parse HEAD":       commit + "\n",
				"symbolic-ref -q HEAD": "refs/heads/feature/x\n",
				"status --porcelain":   " M app/main.go\n?? new.txt\n",
			}),
			want: &report.Source{VCS: "git", Commit: commit, Ref: "refs/heads/feature/x", Dirty: true},
		},
		{
			name: "detached HEAD",
			run: fakeGit(t, "ctx", map[string]string{
				"rev-parse HEAD":     commit + "\n",
				"status --porcelain": "",
			}),
			want: &report.Source{VCS: "git", Commit: commit},
		},
		{
			name: "not a repository",
			run:  fakeGit(t, "ctx", map[string]string{}),
		},
		{
			name: "no git",
			run:  notFound,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Read(context.Background(), "ctx", tc.run)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case tc.want == nil && got != nil:
				t.Errorf("Read = %+v, want nil", got)
			case tc.want != nil && (got == nil || *got != *tc.want):
				t.Errorf("Read = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestGitSourceStatusFails(t *testing.T) {
	run := fakeGit(t, "ctx", map[string]string{"rev-parse HEAD": commit + "\n", "symbolic-ref -q HEAD": "refs/heads/main\n"})
	got, err := Read(context.Background(), "ctx", run)
	if err != nil || got != nil {
		t.Fatalf("Read = %+v, %v; want nil, nil when the dirty state is unknown", got, err)
	}
}

func TestGitSourceCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	run := func(ctx context.Context, _ string, _ ...string) ([]byte, error) { return nil, ctx.Err() }
	if _, err := Read(ctx, "ctx", run); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestRunGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	ctx := context.Background()
	got, err := Read(ctx, dir, RunGit)
	if err != nil || got != nil {
		t.Fatalf("outside a repository: Read = %+v, %v; want nil, nil", got, err)
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"-c", "user.name=t", "-c", "user.email=", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "init"},
	} {
		if _, err := RunGit(ctx, dir, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	got, err = Read(ctx, dir, RunGit)
	if err != nil || got == nil || got.Ref != "refs/heads/main" || len(got.Commit) < 40 || got.Dirty {
		t.Fatalf("clean repository: Read = %+v, %v", got, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = Read(ctx, dir, RunGit)
	if err != nil || got == nil || !got.Dirty {
		t.Fatalf("dirty repository: Read = %+v, %v", got, err)
	}
}
