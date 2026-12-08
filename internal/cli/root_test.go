package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
