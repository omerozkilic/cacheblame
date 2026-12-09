package trace

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// syntheticArg is the only build-arg value the recorded fixtures may contain.
const syntheticArg = "synthetic-1"

// forbiddenPatterns catch capture-time details that the scrub step must remove.
// Container paths such as /tmp/x inside RUN commands stay allowed.
var forbiddenPatterns = []struct {
	name string
	re   *regexp.Regexp
}{
	{"home directory", regexp.MustCompile(`/home/|/root/|/Users/|(?i)[a-z]:\\+users`)},
	{"multi-level /tmp path", regexp.MustCompile(`/tmp/[^\s"'/\\]+/`)},
	{"macOS temporary path", regexp.MustCompile(`/var/folders/|/private/var/`)},
	{"session identifier", regexp.MustCompile(`session_[0-9A-Za-z]{16,}`)},
	{"proxy setting", regexp.MustCompile(`(?i)\b(https?|no|all)_proxy\b|ca-bundle`)},
	{"e-mail address", regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}\b`)},
}

var (
	localhostPort = regexp.MustCompile(`localhost(?::|%3A)(\d+)`)
	cmdlineArg    = regexp.MustCompile(`--build-arg[ =]([A-Za-z_][A-Za-z0-9_]*)=(\S*)`)
	base64String  = regexp.MustCompile(`"([A-Za-z0-9+/]{16,}={0,2})"`)
)

// TestFixturesAreScrubbed fails when a file under testdata/ (or a base64
// string inside it) still holds capture-time paths, names or values.
func TestFixturesAreScrubbed(t *testing.T) {
	forbidden := readForbiddenStrings(t)
	n := 0
	err := filepath.WalkDir("testdata", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		n++
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		isReadme := filepath.ToSlash(path) == "testdata/README.md"
		for _, text := range expandBase64(b) {
			checkText(t, path, text, forbidden, isReadme)
		}
		checkBuildArgs(t, path, b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < 50 {
		t.Fatalf("scanned %d files, want the recorded fixtures (at least 50)", n)
	}
}

// readForbiddenStrings returns the list under "### Forbidden strings" in
// testdata/README.md.
func readForbiddenStrings(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	in := false
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "#"):
			in = line == "### Forbidden strings"
		case in && strings.HasPrefix(line, "- `") && strings.HasSuffix(line, "`"):
			out = append(out, strings.TrimSuffix(strings.TrimPrefix(line, "- `"), "`"))
		}
	}
	if len(out) == 0 {
		t.Fatal("testdata/README.md lists no forbidden strings")
	}
	return out
}

// expandBase64 returns the file text plus the decoded text of every JSON
// string that is valid base64 of valid UTF-8 (rawjson log data, history error
// stacks and sources, provenance source data).
func expandBase64(b []byte) []string {
	texts := []string{string(b)}
	for _, m := range base64String.FindAllSubmatch(b, -1) {
		if len(m[1])%4 != 0 {
			continue
		}
		dec, err := base64.StdEncoding.DecodeString(string(m[1]))
		if err != nil || !utf8.Valid(dec) {
			continue
		}
		texts = append(texts, string(dec))
	}
	return texts
}

func checkText(t *testing.T, path, text string, forbidden []string, isReadme bool) {
	t.Helper()
	for _, p := range forbiddenPatterns {
		if m := p.re.FindString(text); m != "" {
			t.Errorf("%s: %s %q", path, p.name, m)
		}
	}
	for _, m := range localhostPort.FindAllStringSubmatch(text, -1) {
		if m[1] != "5000" {
			t.Errorf("%s: registry %q, want localhost:5000", path, m[0])
		}
	}
	for _, m := range cmdlineArg.FindAllStringSubmatch(text, -1) {
		if m[2] != syntheticArg {
			t.Errorf("%s: --build-arg %s has a non-synthetic value", path, m[1])
		}
	}
	if isReadme {
		return
	}
	for _, s := range forbidden {
		if strings.Contains(text, s) {
			t.Errorf("%s: contains capture-time name %q", path, s)
		}
	}
}

// checkBuildArgs fails on any build-arg value other than syntheticArg in JSON
// documents and JSON lines: history BuildArgs and provenance or metadata
// "build-arg:" entries.
func checkBuildArgs(t *testing.T, path string, b []byte) {
	t.Helper()
	switch filepath.Ext(path) {
	case ".json", ".rawjson", ".jsonl":
	default:
		return
	}
	for _, line := range bytes.Split(b, []byte("\n")) {
		var v any
		if json.Unmarshal(line, &v) == nil {
			walkBuildArgs(t, path, v)
		}
	}
	var v any
	if json.Unmarshal(b, &v) == nil {
		walkBuildArgs(t, path, v)
	}
}

func walkBuildArgs(t *testing.T, path string, v any) {
	t.Helper()
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if strings.HasPrefix(k, "build-arg:") && val != syntheticArg {
				t.Errorf("%s: %s has a non-synthetic value", path, k)
			}
			if k == "BuildArgs" {
				args, _ := val.([]any)
				for _, a := range args {
					m, _ := a.(map[string]any)
					if m["Value"] != syntheticArg {
						t.Errorf("%s: BuildArgs %v has a non-synthetic value", path, m["Name"])
					}
				}
			}
			walkBuildArgs(t, path, val)
		}
	case []any:
		for _, e := range x {
			walkBuildArgs(t, path, e)
		}
	}
}
