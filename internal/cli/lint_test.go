package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/internal/testutil/golden"
	"github.com/omerozkilic/cacheblame/internal/testutil/reportschema"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

// lintJSON runs "lint --format json" with args and decodes the report.
func lintJSON(t *testing.T, args ...string) *report.Report {
	t.Helper()
	code, out, errOut := runExit(t, append([]string{"lint", "--format", "json"}, args...)...)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr %q)", code, errOut)
	}
	if errOut != "" {
		t.Fatalf("stderr = %q, want empty", errOut)
	}
	reportschema.Validate(t, []byte(out))
	return reportschema.DecodeStrict(t, []byte(out))
}

func TestLintGolden(t *testing.T) {
	for _, format := range []string{"text", "json", "sarif", "markdown"} {
		t.Run(format, func(t *testing.T) {
			code, out, errOut := runExit(t, "lint", "--format", format, "testdata/lintproject")
			if code != 0 {
				t.Fatalf("exit = %d, want 0 (stderr %q)", code, errOut)
			}
			if errOut != "" {
				t.Fatalf("stderr = %q, want empty", errOut)
			}
			if format == "json" {
				reportschema.Validate(t, []byte(out))
			}
			golden.Assert(t, filepath.Join("testdata", "lint_"+format+".golden"), []byte(out))
		})
	}
}

func TestLintDefaultFailOnNever(t *testing.T) {
	r := lintJSON(t, "testdata/lintproject")
	if len(r.Findings) == 0 {
		t.Fatal("want at least one finding")
	}
}

func TestLintFailOnSeverity(t *testing.T) {
	code, out, errOut := runExit(t, "lint", "--fail-on", "severity:note", "testdata/lintproject")
	if code != 2 {
		t.Fatalf("exit = %d, want 2 (stderr %q)", code, errOut)
	}
	if !strings.Contains(out, "CB501") {
		t.Fatalf("stdout = %q, want the report", out)
	}
	// ADR-0014: a non-zero exit always has a message on stderr.
	if want := "Error: 1 finding violates --fail-on\n"; errOut != want {
		t.Fatalf("stderr = %q, want %q", errOut, want)
	}
}

func TestLintFailOnRepeatable(t *testing.T) {
	code, _, errOut := runExit(t, "lint", "--fail-on", "code:CB010", "--fail-on", "code:CB501", "testdata/lintproject")
	if code != 2 {
		t.Fatalf("exit = %d, want 2 (stderr %q)", code, errOut)
	}
}

func TestLintBadFailOn(t *testing.T) {
	code, out, errOut := runExit(t, "lint", "--fail-on", "bogus", "testdata/lintproject")
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if out != "" {
		t.Fatalf("stdout = %q, want empty", out)
	}
	if !strings.HasPrefix(errOut, `Error: unknown --fail-on term "bogus"`) {
		t.Fatalf("stderr = %q", errOut)
	}
}

func TestLintParseError(t *testing.T) {
	code, out, errOut := runExit(t, "lint", "testdata/broken")
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if out != "" {
		t.Fatalf("stdout = %q, want empty", out)
	}
	if !strings.HasPrefix(errOut, "Error: testdata/broken/Dockerfile:2: ") {
		t.Fatalf("stderr = %q", errOut)
	}
}

func TestLintMissingDockerfile(t *testing.T) {
	dir := t.TempDir()
	code, out, errOut := runExit(t, "lint", dir)
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if out != "" {
		t.Fatalf("stdout = %q, want empty", out)
	}
	if !strings.HasPrefix(errOut, `Error: cannot read Dockerfile "`) {
		t.Fatalf("stderr = %q", errOut)
	}
	if strings.Contains(errOut, dir) {
		t.Fatalf("stderr = %q, must not contain the absolute path", errOut)
	}
}

func TestLintTooManyArgs(t *testing.T) {
	code, out, _ := runExit(t, "lint", "a", "b")
	if code != 1 || out != "" {
		t.Fatalf("exit = %d, stdout = %q; want 1 and empty", code, out)
	}
}

func TestLintLowercaseFallback(t *testing.T) {
	r := lintJSON(t, "testdata/lowercase")
	// Case-insensitive file systems open "Dockerfile" first, as docker does.
	if !strings.EqualFold(r.Inputs.Dockerfile, "testdata/lowercase/dockerfile") {
		t.Fatalf("inputs.dockerfile = %q", r.Inputs.Dockerfile)
	}
}

func TestLintFileFlag(t *testing.T) {
	r := lintJSON(t, "-f", "testdata/lintproject/Dockerfile", "testdata/argdefaults")
	if r.Inputs.Dockerfile != "testdata/lintproject/Dockerfile" {
		t.Fatalf("inputs.dockerfile = %q", r.Inputs.Dockerfile)
	}
	if r.Inputs.Context != "testdata/argdefaults" {
		t.Fatalf("inputs.context = %q", r.Inputs.Context)
	}
}

func TestLintUnsupportedFormat(t *testing.T) {
	code, out, errOut := runExit(t, "lint", "--format", "yaml", "testdata/lintproject")
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if out != "" {
		t.Fatalf("stdout = %q, want empty", out)
	}
	if !strings.Contains(errOut, "(want text, json, sarif or markdown)") {
		t.Fatalf("stderr = %q", errOut)
	}
}

func TestLintDockerfileSpecificIgnoreWins(t *testing.T) {
	r := lintJSON(t, "testdata/specific-ignore")
	if want := "testdata/specific-ignore/Dockerfile.dockerignore"; r.Inputs.IgnoreFile != want {
		t.Fatalf("inputs.ignoreFile = %q, want %q", r.Inputs.IgnoreFile, want)
	}
}

func TestLintNeverPrintsArgDefaults(t *testing.T) {
	for _, format := range []string{"text", "json", "sarif", "markdown"} {
		t.Run(format, func(t *testing.T) {
			code, out, errOut := runExit(t, "lint", "--format", format, "--fail-on", "any", "testdata/argdefaults")
			if code != 0 && code != 2 {
				t.Fatalf("exit = %d (stderr %q)", code, errOut)
			}
			for _, secret := range []string{"9.9.9-sentinel", "c0ffee-sentinel"} {
				if strings.Contains(out, secret) || strings.Contains(errOut, secret) {
					t.Fatalf("output contains %q:\nstdout: %s\nstderr: %s", secret, out, errOut)
				}
			}
		})
	}
}

func TestLintNeverEmitsAbsolutePaths(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"Dockerfile", "app.txt"} {
		data, err := os.ReadFile(filepath.Join("testdata", "lintproject", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	df := filepath.Join(dir, "Dockerfile")
	for _, format := range []string{"text", "json", "sarif", "markdown"} {
		t.Run(format, func(t *testing.T) {
			code, out, errOut := runExit(t, "lint", "--format", format, "-f", df, dir)
			if code != 0 {
				t.Fatalf("exit = %d (stderr %q)", code, errOut)
			}
			for _, abs := range []string{dir, filepath.ToSlash(dir)} {
				if strings.Contains(out, abs) || strings.Contains(errOut, abs) {
					t.Fatalf("output contains %q:\n%s", abs, out)
				}
			}
			if format != "json" {
				return
			}
			var r report.Report
			if err := json.Unmarshal([]byte(out), &r); err != nil {
				t.Fatal(err)
			}
			if r.Inputs.Dockerfile != "Dockerfile" || filepath.IsAbs(r.Inputs.Context) {
				t.Fatalf("inputs = %+v, want relative paths", r.Inputs)
			}
		})
	}
}
