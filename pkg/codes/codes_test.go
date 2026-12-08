package codes

import (
	"bufio"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const docsDir = "../../docs/codes"

func TestAllSortedAndUnique(t *testing.T) {
	all := All()
	if len(all) == 0 {
		t.Fatal("All() returned no codes")
	}
	for i := 1; i < len(all); i++ {
		if all[i-1].ID >= all[i].ID {
			t.Errorf("All() not sorted and unique: %q before %q", all[i-1].ID, all[i].ID)
		}
	}
}

func TestAllReturnsCopy(t *testing.T) {
	all := All()
	if len(all) == 0 || len(all[0].FixKinds) == 0 {
		t.Fatal("All() returned no codes with fix kinds")
	}
	all[0].ID = "CB999"
	all[0].FixKinds[0] = "changed"
	if got := All()[0]; got.ID == "CB999" || got.FixKinds[0] == "changed" {
		t.Errorf("mutating the result of All() changed the registry: %+v", got)
	}
}

func TestRegistryValues(t *testing.T) {
	type row struct {
		ID, Name, Title, Family, DefaultSeverity string
		FixKinds                                 []string
	}
	want := []row{
		{"CB010", "LikelyIgnorablePathInContext", "Likely-ignorable path in the build context", "build-context", "warning", []string{"dockerignore-append"}},
		{"CB500", "WholeContextCopyBeforeDependencyInstall", "Whole build context copied before dependency install", "lint", "warning", []string{"reorder-copy", "manual"}},
		{"CB501", "MissingDockerignore", "Missing .dockerignore", "lint", "warning", []string{"dockerignore-append", "manual"}},
		{"CB502", "UnpinnedBaseImage", "Unpinned base image", "lint", "warning", []string{"pin-base-image"}},
		{"CB503", "VolatileArgDeclaredEarly", "Volatile ARG declared early", "lint", "warning", []string{"move-arg-later", "manual"}},
	}
	all := All()
	if len(all) != len(want) {
		t.Fatalf("All() has %d codes, want %d", len(all), len(want))
	}
	for i, w := range want {
		c := all[i]
		got := row{c.ID, c.Name, c.Title, c.Family, c.DefaultSeverity, c.FixKinds}
		if !reflect.DeepEqual(got, w) {
			t.Errorf("code %d:\n got  %+v\n want %+v", i, got, w)
		}
		if c.Short == "" || c.Full == "" || c.FixGuidance == "" {
			t.Errorf("%s: Short, Full and FixGuidance must be set", c.ID)
		}
		if strings.Count(strings.TrimSpace(c.Short), "\n") != 0 || !strings.HasSuffix(c.Short, ".") {
			t.Errorf("%s: Short must be one sentence ending in a period: %q", c.ID, c.Short)
		}
		if wantURL := DocsBase + w.ID + ".md"; c.DocsURL() != wantURL {
			t.Errorf("%s: DocsURL() = %q, want %q", c.ID, c.DocsURL(), wantURL)
		}
	}
}

func TestDocsBase(t *testing.T) {
	const want = "https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/"
	if DocsBase != want {
		t.Errorf("DocsBase = %q, want %q", DocsBase, want)
	}
}

func TestLookup(t *testing.T) {
	c, ok := Lookup("CB502")
	if !ok || c.ID != "CB502" || c.Name != "UnpinnedBaseImage" {
		t.Errorf("Lookup(CB502) = %+v, %v", c, ok)
	}
	for _, id := range []string{"", "CB001", "CB900", "cb502", "CB5020"} {
		if _, ok := Lookup(id); ok {
			t.Errorf("Lookup(%q) found a code, want none", id)
		}
	}
}

var wantSections = []string{
	"What it means",
	"Why it breaks the cache",
	"How cacheblame detects it",
	"Evidence fields",
	"Fix",
	"Known false positives",
	"Examples",
}

func TestDocsPagesMatchRegistry(t *testing.T) {
	for _, c := range All() {
		t.Run(c.ID, func(t *testing.T) {
			lines := readLines(t, filepath.Join(docsDir, c.ID+".md"))
			if want := "# " + c.ID + ": " + c.Title; len(lines) == 0 || lines[0] != want {
				t.Errorf("first line = %q, want %q", first(lines), want)
			}
			var h2 []string
			inFence := false
			for _, l := range lines {
				if strings.HasPrefix(l, "```") {
					inFence = !inFence
					continue
				}
				if !inFence && strings.HasPrefix(l, "## ") {
					h2 = append(h2, strings.TrimPrefix(l, "## "))
				}
			}
			if !slices.Equal(h2, wantSections) {
				t.Errorf("H2 sections = %q, want %q", h2, wantSections)
			}
			body := strings.Join(lines, "\n")
			for _, k := range c.FixKinds {
				if !strings.Contains(body, "`"+k+"`") {
					t.Errorf("page does not mention fix kind `%s`", k)
				}
			}
		})
	}
}

func TestDocsIndexLinksEveryPage(t *testing.T) {
	index := strings.Join(readLines(t, filepath.Join(docsDir, "README.md")), "\n")
	for _, c := range All() {
		link := "[" + c.ID + ": " + c.Title + "](" + c.ID + ".md)"
		if !strings.Contains(index, link) {
			t.Errorf("docs/codes/README.md does not contain %s", link)
		}
	}
}

func TestNoDocsPageWithoutRegistryEntry(t *testing.T) {
	entries, err := os.ReadDir(docsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || name == "README.md" {
			continue
		}
		id, ok := strings.CutSuffix(name, ".md")
		if !ok {
			t.Errorf("unexpected file in docs/codes: %s", name)
			continue
		}
		if _, ok := Lookup(id); !ok {
			t.Errorf("docs/codes/%s has no registry entry", name)
		}
	}
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var lines []string
	s := bufio.NewScanner(f)
	for s.Scan() {
		lines = append(lines, s.Text())
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}

func first(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return lines[0]
}
