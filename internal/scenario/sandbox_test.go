package scenario

import (
	"bytes"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/internal/cli"
	"github.com/omerozkilic/cacheblame/pkg/codes"
)

// expectedAlerts lists the code-scanning alerts the SARIF sandbox must show
// (hack/sarif-sandbox/README.md).
const expectedAlerts = "../../hack/sarif-sandbox/expected-alerts.json"

// sandboxFixtures is the directory of the sandbox repository that sync.sh
// copies the scenarios into.
const sandboxFixtures = "fixtures"

// sandboxDotGit is the name sync.sh gives every _dot_git path segment, since
// a nested .git directory cannot be committed to the sandbox either.
const sandboxDotGit = "dot_git"

// alert is one entry of expected-alerts.json.
type alert struct {
	Scenario string `json:"scenario"`
	Rule     string `json:"rule"`
	Path     string `json:"path"`
	Line     int    `json:"line"`
}

// expectedFinding is the part of a finding in a scenario's expected.json
// that an alert is matched against.
type expectedFinding struct {
	Code     string `json:"code"`
	Location struct {
		File string `json:"file"`
		Line int    `json:"line"`
	} `json:"location"`
}

func readExpectedAlerts(t *testing.T) []alert {
	t.Helper()
	data, err := os.ReadFile(expectedAlerts)
	if err != nil {
		t.Fatal(err)
	}
	var alerts []alert
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&alerts); err != nil {
		t.Fatalf("%s: %v", expectedAlerts, err)
	}
	return alerts
}

func TestSandboxCoversEveryCode(t *testing.T) {
	alerts := readExpectedAlerts(t)
	for _, c := range codes.Static() {
		if !slices.ContainsFunc(alerts, func(a alert) bool { return a.Rule == c.ID }) {
			t.Errorf("%s: no entry in expected-alerts.json", c.ID)
		}
	}
	for _, a := range alerts {
		data, err := os.ReadFile(filepath.Join(lintScenarios, a.Scenario, expectedFile))
		if err != nil {
			t.Errorf("%+v: scenario: %v", a, err)
			continue
		}
		var r struct {
			Findings []expectedFinding `json:"findings"`
		}
		if err := json.Unmarshal(data, &r); err != nil {
			t.Errorf("%+v: %s: %v", a, expectedFile, err)
			continue
		}
		found := slices.ContainsFunc(r.Findings, func(f expectedFinding) bool {
			return f.Code == a.Rule &&
				path.Join(sandboxFixtures, a.Scenario, f.Location.File) == a.Path &&
				f.Location.Line == a.Line
		})
		if !found {
			t.Errorf("%+v: %s has no %s finding at that file and line", a, expectedFile, a.Rule)
		}
	}
}

// TestSandboxSARIFMatchesExpectedAlerts lays the scenarios out as sync.sh
// does (fixtures/<scenario>/, _dot_git renamed to dot_git) and runs the
// sarif-smoke command from the sandbox root, so that renaming .git cannot
// silently remove an expected finding.
func TestSandboxSARIFMatchesExpectedAlerts(t *testing.T) {
	alerts := readExpectedAlerts(t)
	root, err := filepath.Abs(lintScenarios)
	if err != nil {
		t.Fatal(err)
	}
	sandbox := t.TempDir()
	for _, a := range alerts {
		if err := copySandboxScenario(filepath.Join(root, a.Scenario), filepath.Join(sandbox, sandboxFixtures, a.Scenario)); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(sandbox)
	for _, a := range alerts {
		dir := sandboxFixtures + "/" + a.Scenario
		var stdout, stderr bytes.Buffer
		code := cli.Run(info, []string{"lint", "--format", "sarif", "-f", dir + "/Dockerfile", dir}, &stdout, &stderr)
		if code != 0 {
			t.Errorf("%s: exit %d, stderr %q", a.Scenario, code, stderr.String())
			continue
		}
		var log struct {
			Runs []struct {
				Results []struct {
					RuleID    string `json:"ruleId"`
					Locations []struct {
						PhysicalLocation struct {
							ArtifactLocation struct {
								URI string `json:"uri"`
							} `json:"artifactLocation"`
							Region struct {
								StartLine int `json:"startLine"`
							} `json:"region"`
						} `json:"physicalLocation"`
					} `json:"locations"`
				} `json:"results"`
			} `json:"runs"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &log); err != nil {
			t.Fatalf("%s: %v", a.Scenario, err)
		}
		found := false
		for _, run := range log.Runs {
			for _, res := range run.Results {
				for _, l := range res.Locations {
					pl := l.PhysicalLocation
					found = found || res.RuleID == a.Rule && pl.ArtifactLocation.URI == a.Path && pl.Region.StartLine == a.Line
				}
			}
		}
		if !found {
			t.Errorf("%+v: no matching SARIF result in\n%s", a, stdout.String())
		}
	}
}

// copySandboxScenario copies a scenario as sync.sh does: without
// scenario.json and expected.json, with _dot_git renamed to dot_git.
func copySandboxScenario(src, dst string) error {
	if err := copyScenario(src, dst); err != nil {
		return err
	}
	// copyScenario renamed _dot_git to .git; the sandbox uses dot_git.
	var gits []string
	err := filepath.WalkDir(dst, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			gits = append(gits, p)
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, g := range slices.Backward(gits) {
		if err := os.Rename(g, strings.TrimSuffix(g, ".git")+sandboxDotGit); err != nil {
			return err
		}
	}
	return nil
}

// sarifSmoke is the workflow sync.sh installs in the sandbox.
const sarifSmoke = "../../hack/sarif-sandbox/sarif-smoke.yml"

var matrixEntry = regexp.MustCompile(`(?m)^\s+- (CB[0-9]{3}-[a-z0-9-]+)\s*$`)

func TestSandboxMatrixListsEveryScenario(t *testing.T) {
	data, err := os.ReadFile(sarifSmoke)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range matrixEntry.FindAllStringSubmatch(string(data), -1) {
		got = append(got, m[1])
	}
	var want []string
	for _, a := range readExpectedAlerts(t) {
		want = append(want, a.Scenario)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(slices.Compact(got), slices.Compact(want)) {
		t.Errorf("sarif-smoke.yml matrix = %v, want the scenarios of expected-alerts.json %v", got, want)
	}
}
