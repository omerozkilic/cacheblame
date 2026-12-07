package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/internal/buildinfo"
)

var update = flag.Bool("update", false, "rewrite golden files")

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

func assertGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("output mismatch for %s\n got: %q\nwant: %q", name, got, want)
	}
}

func TestVersionText(t *testing.T) {
	out, _, err := run(t, "version")
	if err != nil {
		t.Fatal(err)
	}
	assertGolden(t, "version.golden", out)
}

func TestVersionTextOmitsUnknownFields(t *testing.T) {
	var out, errOut bytes.Buffer
	info := buildinfo.Info{Version: "v0.0.1", GoVersion: "go1.27.4", Platform: "linux/amd64"}
	cmd := NewRootCmd(info, &out, &errOut)
	cmd.SetArgs([]string{"version"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	assertGolden(t, "version_minimal.golden", out.String())
}

func TestVersionJSON(t *testing.T) {
	out, _, err := run(t, "version", "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	assertGolden(t, "version_json.golden", out)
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
