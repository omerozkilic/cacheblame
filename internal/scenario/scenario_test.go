package scenario

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

const lintScenarios = "../../testdata/scenarios/lint"

// scenarioDirs returns the scenario directory names under root, sorted.
func scenarioDirs(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	if len(dirs) == 0 {
		t.Fatalf("no scenarios in %s", root)
	}
	return dirs
}

func TestLintScenarios(t *testing.T) {
	root, err := filepath.Abs(lintScenarios)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range scenarioDirs(t, root) {
		t.Run(name, func(t *testing.T) {
			Run(t, filepath.Join(root, name))
		})
	}
}

var dirName = regexp.MustCompile(`^(CB[0-9]{3})-[a-z0-9]+(-[a-z0-9]+)*$`)

func TestEveryCodeHasScenarios(t *testing.T) {
	positive := map[string]bool{}
	negative := map[string]bool{}
	for _, name := range scenarioDirs(t, lintScenarios) {
		m := dirName.FindStringSubmatch(name)
		if m == nil {
			t.Errorf("scenario %q: name must be <CODE>-<kebab-description>", name)
			continue
		}
		code := m[1]
		data, err := os.ReadFile(filepath.Join(lintScenarios, name, "expected.json"))
		if err != nil {
			t.Errorf("scenario %q: %v", name, err)
			continue
		}
		var r struct {
			Findings []struct {
				Code string `json:"code"`
			} `json:"findings"`
		}
		if err := json.Unmarshal(data, &r); err != nil {
			t.Errorf("scenario %q: expected.json: %v", name, err)
			continue
		}
		found := false
		for _, f := range r.Findings {
			found = found || f.Code == code
		}
		if found {
			positive[code] = true
		} else {
			negative[code] = true
		}
	}
	for code := range positive {
		if !negative[code] {
			t.Errorf("%s has no negative scenario (one without a %s finding)", code, code)
		}
	}
	for code := range negative {
		if !positive[code] {
			t.Errorf("%s has no positive scenario (one with a %s finding)", code, code)
		}
	}
}

func TestCopyRenamesDotGit(t *testing.T) {
	src := t.TempDir()
	for _, f := range []string{"_dot_git/HEAD", "a/_dot_git/config", "scenario.json", "expected.json", "Dockerfile"} {
		p := filepath.Join(src, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dst := t.TempDir()
	if err := copyScenario(src, dst); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{".git/HEAD", "a/.git/config", "Dockerfile"} {
		if _, err := os.Stat(filepath.Join(dst, filepath.FromSlash(want))); err != nil {
			t.Errorf("missing %s: %v", want, err)
		}
	}
	for _, absent := range []string{"_dot_git", "scenario.json", "expected.json"} {
		if _, err := os.Stat(filepath.Join(dst, absent)); err == nil {
			t.Errorf("%s was copied", absent)
		}
	}
}
