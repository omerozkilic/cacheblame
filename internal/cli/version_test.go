package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/internal/buildinfo"
	"github.com/omerozkilic/cacheblame/internal/testutil/golden"
)

var fixedInfo = buildinfo.Info{
	Version:   "v1.2.3",
	Commit:    "abc1234",
	Date:      "2026-12-06T00:00:00Z",
	GoVersion: "go1.27.4",
	Platform:  "linux/amd64",
}

func run(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := NewRootCmd(fixedInfo, &out, &errOut)
	cmd.SetArgs(args)
	err = cmd.Execute()
	return out.String(), errOut.String(), err
}

func TestVersionText(t *testing.T) {
	out, _, err := run(t, "version")
	if err != nil {
		t.Fatal(err)
	}
	golden.Assert(t, filepath.Join("testdata", "version.golden"), []byte(out))
}

func TestVersionTextOmitsUnknownFields(t *testing.T) {
	var out, errOut bytes.Buffer
	info := buildinfo.Info{Version: "v0.0.1", GoVersion: "go1.27.4", Platform: "linux/amd64"}
	cmd := NewRootCmd(info, &out, &errOut)
	cmd.SetArgs([]string{"version"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	golden.Assert(t, filepath.Join("testdata", "version_minimal.golden"), out.Bytes())
}

func TestVersionJSON(t *testing.T) {
	out, _, err := run(t, "version", "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	golden.Assert(t, filepath.Join("testdata", "version_json.golden"), []byte(out))
	var got buildinfo.Info
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if got != fixedInfo {
		t.Fatalf("round trip = %+v, want %+v", got, fixedInfo)
	}
}

func TestVersionRejectsUnknownFormat(t *testing.T) {
	out, errOut, err := run(t, "version", "--format", "yaml")
	if err == nil {
		t.Fatal("expected error")
	}
	if out != "" {
		t.Fatalf("stdout = %q, want empty", out)
	}
	if !strings.Contains(err.Error()+errOut, `unsupported format "yaml"`) {
		t.Fatalf("error = %v, stderr = %q", err, errOut)
	}
}

func TestVersionRejectsSarif(t *testing.T) {
	code, out, errOut := runExit(t, "version", "--format", "sarif")
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if out != "" {
		t.Fatalf("stdout = %q, want empty", out)
	}
	want := `unsupported format "sarif" for version (want text or json)`
	if !strings.Contains(errOut, want) {
		t.Fatalf("stderr = %q, want it to contain %q", errOut, want)
	}
}

func TestFormatFlagIsPersistent(t *testing.T) {
	code, out, errOut := runExit(t, "--format", "json", "version")
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr %q)", code, errOut)
	}
	golden.Assert(t, filepath.Join("testdata", "version_json.golden"), []byte(out))
}

func TestUnknownCommandWritesNothingToStdout(t *testing.T) {
	out, errOut, err := run(t, "nope")
	if err == nil {
		t.Fatal("expected error")
	}
	if out != "" {
		t.Fatalf("stdout = %q, want empty", out)
	}
	if !strings.Contains(err.Error()+errOut, "unknown command") {
		t.Fatalf("error = %v, stderr = %q", err, errOut)
	}
}
