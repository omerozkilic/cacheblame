package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func runExit(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = Run(fixedInfo, args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestBareInvocationPrintsUsageToStderr(t *testing.T) {
	var out, errOut bytes.Buffer
	code := Run(fixedInfo, nil, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if out.String() != "" {
		t.Fatalf("stdout = %q, want empty", out.String())
	}
	if !strings.Contains(errOut.String(), "Usage:") {
		t.Fatalf("stderr = %q, want usage", errOut.String())
	}
	if strings.Contains(errOut.String(), "Error:") {
		t.Fatalf("stderr = %q, want no Error: line", errOut.String())
	}
}

func TestHelpUnknownTopicFails(t *testing.T) {
	code, out, errOut := runExit(t, "help", "nope")
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if out != "" {
		t.Fatalf("stdout = %q, want empty", out)
	}
	for _, want := range []string{`Error: unknown help topic "nope"`, "Run 'cacheblame --help' for usage."} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("stderr = %q, want it to contain %q", errOut, want)
		}
	}
}

func TestExplicitHelpGoesToStdout(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"help"}, {"help", "version"}, {"version", "-h"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, out, errOut := runExit(t, args...)
			if code != 0 {
				t.Fatalf("exit = %d, want 0 (stderr %q)", code, errOut)
			}
			if !strings.Contains(out, "Usage:") {
				t.Fatalf("stdout = %q, want usage", out)
			}
			if errOut != "" {
				t.Fatalf("stderr = %q, want empty", errOut)
			}
		})
	}
}

func TestRootVersionFlag(t *testing.T) {
	code, out, errOut := runExit(t, "--version")
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr %q)", code, errOut)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "version.golden"))
	if err != nil {
		t.Fatal(err)
	}
	if out != string(want) {
		t.Fatalf("stdout = %q, want %q", out, want)
	}
}

func TestUnknownCommandExitsOne(t *testing.T) {
	code, out, errOut := runExit(t, "nope")
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if out != "" {
		t.Fatalf("stdout = %q, want empty", out)
	}
	if !strings.Contains(errOut, "unknown command") {
		t.Fatalf("stderr = %q, want unknown command", errOut)
	}
}

// runWithFailingCmd runs a root command extended with a "fail" subcommand
// that returns err, and reports the exit code and stderr.
func runWithFailingCmd(t *testing.T, err error) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	root := NewRootCmd(fixedInfo, &out, &errOut)
	root.AddCommand(&cobra.Command{
		Use:  "fail",
		RunE: func(*cobra.Command, []string) error { return err },
	})
	code = runRoot(root, []string{"fail"}, &errOut)
	return code, out.String(), errOut.String()
}

func TestExitErrorWithoutMessage(t *testing.T) {
	code, out, errOut := runWithFailingCmd(t, &ExitError{Code: 2})
	if code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
	if out != "" || errOut != "" {
		t.Fatalf("stdout = %q, stderr = %q, want both empty", out, errOut)
	}
}

func TestExitErrorWithMessage(t *testing.T) {
	code, out, errOut := runWithFailingCmd(t, &ExitError{Code: 1, Err: errors.New("boom")})
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if out != "" {
		t.Fatalf("stdout = %q, want empty", out)
	}
	if errOut != "Error: boom\n" {
		t.Fatalf("stderr = %q, want %q", errOut, "Error: boom\n")
	}
}

func TestPlainErrorExitsOne(t *testing.T) {
	code, _, errOut := runWithFailingCmd(t, errors.New("plain"))
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if errOut != "Error: plain\n" {
		t.Fatalf("stderr = %q, want %q", errOut, "Error: plain\n")
	}
}

func TestExitErrorMessageAndUnwrap(t *testing.T) {
	inner := errors.New("boom")
	if got := (&ExitError{Code: 1, Err: inner}).Error(); got != "boom" {
		t.Fatalf("Error() = %q, want %q", got, "boom")
	}
	if got := (&ExitError{Code: 2}).Error(); got != "exit status 2" {
		t.Fatalf("Error() = %q, want %q", got, "exit status 2")
	}
	if !errors.Is(&ExitError{Code: 1, Err: inner}, inner) {
		t.Fatal("errors.Is did not unwrap to the inner error")
	}
}

func TestCheckFormat(t *testing.T) {
	tests := []struct {
		format  string
		allowed []string
		want    string
	}{
		{"json", []string{"text", "json"}, ""},
		{"sarif", []string{"text", "json"}, `unsupported format "sarif" for version (want text or json)`},
		{"yaml", []string{"text", "json", "sarif"}, `unsupported format "yaml" for version (want text, json or sarif)`},
	}
	for _, tt := range tests {
		err := checkFormat("version", tt.format, tt.allowed...)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != tt.want {
			t.Errorf("checkFormat(%q, %v) = %q, want %q", tt.format, tt.allowed, got, tt.want)
		}
	}
}
