// Package scenario runs the scenario catalog under testdata/scenarios: small
// projects that each drive a cacheblame command end to end and compare its
// output with a golden file. It is a test helper; only tests import it.
package scenario

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/internal/buildinfo"
	"github.com/omerozkilic/cacheblame/internal/cli"
	"github.com/omerozkilic/cacheblame/internal/testutil/golden"
	"github.com/omerozkilic/cacheblame/internal/testutil/reportschema"
)

// Scenario is the content of a scenario's scenario.json.
type Scenario struct {
	Description string   `json:"description"`
	Args        []string `json:"args"` // e.g. ["lint", "--format", "json", "."]
	ExitCode    int      `json:"exitCode"`
}

// Files of a scenario directory that describe the scenario and are not part
// of the project under test.
const (
	scenarioFile = "scenario.json"
	expectedFile = "expected.json"
)

// dotGit is the stand-in name for ".git" in scenario directories, since a
// nested .git directory cannot be committed.
const dotGit = "_dot_git"

// info is the build information every scenario runs with, so that the
// reports do not depend on the toolchain or platform.
var info = buildinfo.Info{Version: "v0.0.0-scenario", GoVersion: "go", Platform: "test"}

// Run runs the scenario in dir (an absolute path): it copies the project to
// a temporary directory, changes into it, runs cacheblame with the
// scenario's arguments and checks the exit code, an empty stderr and stdout
// against <dir>/expected.json. JSON reports are also validated against the
// report schema. Run changes the working directory, so scenarios cannot run
// in parallel.
func Run(t *testing.T, dir string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, scenarioFile)) //nolint:gosec // dir is chosen by the calling test
	if err != nil {
		t.Fatal(err)
	}
	var sc Scenario
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&sc); err != nil {
		t.Fatalf("%s: %v", scenarioFile, err)
	}

	work := t.TempDir()
	if err := copyScenario(dir, work); err != nil {
		t.Fatal(err)
	}
	t.Chdir(work)

	var stdout, stderr bytes.Buffer
	code := cli.Run(info, sc.Args, &stdout, &stderr)
	if code != sc.ExitCode {
		t.Errorf("exit = %d, want %d (stderr %q)", code, sc.ExitCode, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}
	golden.Assert(t, filepath.Join(dir, expectedFile), stdout.Bytes())
	if isJSON(sc.Args) {
		reportschema.Validate(t, stdout.Bytes())
	}
}

// isJSON reports whether args select the JSON format.
func isJSON(args []string) bool {
	for i, a := range args {
		if a == "--format=json" || a == "--format" && i+1 < len(args) && args[i+1] == "json" {
			return true
		}
	}
	return false
}

// copyScenario copies the project in src to dst, leaving out scenario.json
// and expected.json and renaming every _dot_git path segment to .git.
func copyScenario(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == scenarioFile || rel == expectedFile {
			return nil
		}
		segs := strings.Split(rel, string(filepath.Separator))
		for i, s := range segs {
			if s == dotGit {
				segs[i] = ".git"
			}
		}
		target := filepath.Join(dst, filepath.Join(segs...))
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		data, err := os.ReadFile(p) //nolint:gosec // p lies inside the scenario directory
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600) //nolint:gosec // target lies inside the temporary directory dst
	})
}
