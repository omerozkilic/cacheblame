package scenario

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/moby/buildkit/frontend/dockerfile/instructions"
	"github.com/moby/buildkit/frontend/dockerfile/parser"

	"github.com/omerozkilic/cacheblame/internal/cli"
	"github.com/omerozkilic/cacheblame/internal/testutil/golden"
	"github.com/omerozkilic/cacheblame/internal/testutil/reportschema"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

// corpusRoot holds the DoD corpus: real Dockerfiles from open-source
// projects, vendored with their licences (testdata/corpus/README.md).
const corpusRoot = "../../testdata/corpus"

// corpusArgs is the command every corpus fixture is linted with.
var corpusArgs = []string{"lint", "--format", "json", "."}

// source is the content of a corpus fixture's SOURCE.json.
type source struct {
	Repository  string `json:"repository"`
	Path        string `json:"path"`
	Commit      string `json:"commit"`
	Licence     string `json:"licence"`
	Fetched     string `json:"fetched"`
	IgnoreFile  string `json:"ignoreFile,omitempty"`
	LicenseFile string `json:"licenseFile"`
	NoticeFile  string `json:"noticeFile,omitempty"`
}

// allowedLicences are the upstream licences a corpus fixture may carry:
// those compatible with Apache-2.0 (ADR-0004). AGPL, BUSL and other
// source-available licences are never vendored.
var allowedLicences = []string{"Apache-2.0", "MIT", "BSD-2-Clause", "BSD-3-Clause", "ISC"}

var (
	commitSHA = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	isoDate   = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
)

// corpusFixtures returns the absolute paths of the corpus fixtures, sorted.
func corpusFixtures(t *testing.T) []string {
	t.Helper()
	root, err := filepath.Abs(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, name := range scenarioDirs(t, root) {
		dirs = append(dirs, filepath.Join(root, name))
	}
	return dirs
}

// TestCorpus lints every corpus Dockerfile in its fixture directory and
// compares the JSON report with the fixture's expected.json.
func TestCorpus(t *testing.T) {
	for _, dir := range corpusFixtures(t) {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			t.Chdir(dir)
			var stdout, stderr bytes.Buffer
			code := cli.Run(info, corpusArgs, &stdout, &stderr)
			if code != 0 {
				t.Errorf("exit = %d, want 0 (stderr %q)", code, stderr.String())
			}
			if stderr.Len() != 0 {
				t.Errorf("stderr = %q, want empty", stderr.String())
			}
			golden.Assert(t, filepath.Join(dir, expectedFile), stdout.Bytes())
			reportschema.Validate(t, stdout.Bytes())
		})
	}
}

// TestCorpusSources checks that every fixture names its upstream source at
// a full commit SHA under an allowed licence and vendors the files the
// refresh script fetches.
func TestCorpusSources(t *testing.T) {
	dirs := corpusFixtures(t)
	if len(dirs) != 11 {
		t.Errorf("corpus has %d fixtures, want 11 (ten open-source Dockerfiles and cacheblame's own)", len(dirs))
	}
	for _, dir := range dirs {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			src := readSource(t, dir)
			if want := strings.ReplaceAll(src.Repository, "/", "__"); filepath.Base(dir) != want {
				t.Errorf("directory name = %q, want %q", filepath.Base(dir), want)
			}
			if src.Path == "" || src.LicenseFile == "" {
				t.Errorf("path and licenseFile are required: %+v", src)
			}
			if !commitSHA.MatchString(src.Commit) {
				t.Errorf("commit %q is not a full SHA", src.Commit)
			}
			if !isoDate.MatchString(src.Fetched) {
				t.Errorf("fetched %q is not YYYY-MM-DD", src.Fetched)
			}
			if !slices.Contains(allowedLicences, src.Licence) {
				t.Errorf("licence %q is not in %v (ADR-0004)", src.Licence, allowedLicences)
			}
			want := map[string]bool{
				"Dockerfile":    true,
				"LICENSE":       true,
				".dockerignore": src.IgnoreFile != "",
				"NOTICE":        src.NoticeFile != "",
			}
			for name, present := range want {
				_, err := os.Stat(filepath.Join(dir, name))
				if present && err != nil {
					t.Errorf("%s: %v", name, err)
				}
				if !present && err == nil {
					t.Errorf("%s is vendored but SOURCE.json does not list it", name)
				}
			}
		})
	}
}

func readSource(t *testing.T, dir string) source {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "SOURCE.json")) //nolint:gosec // dir lies inside the corpus
	if err != nil {
		t.Fatal(err)
	}
	var src source
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&src); err != nil {
		t.Fatalf("SOURCE.json: %v", err)
	}
	return src
}

// readCorpusReport decodes the golden report of the named fixture.
func readCorpusReport(t *testing.T, name string) *report.Report {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(corpusRoot, name, expectedFile)) //nolint:gosec // name is a fixed fixture name
	if err != nil {
		t.Fatal(err)
	}
	return reportschema.DecodeStrict(t, data)
}

// findingsWith returns the findings of r with the given code.
func findingsWith(r *report.Report, code string) []report.Finding {
	var out []report.Finding
	for _, f := range r.Findings {
		if f.Code == code {
			out = append(out, f)
		}
	}
	return out
}

// TestCorpusExpectations pins the behaviour the corpus was chosen for
// (design Appendix A), so that a regenerated golden cannot silently lose it.
func TestCorpusExpectations(t *testing.T) {
	t.Run("moby__buildkit has a custom-frontend notice", func(t *testing.T) {
		r := readCorpusReport(t, "moby__buildkit")
		if !slices.ContainsFunc(r.Notices, func(n report.Notice) bool { return n.Kind == report.NoticeCustomFrontend }) {
			t.Errorf("notices = %+v, want a %s notice", r.Notices, report.NoticeCustomFrontend)
		}
	})
	t.Run("apache__airflow has no CB503", func(t *testing.T) {
		if fs := findingsWith(readCorpusReport(t, "apache__airflow"), "CB503"); len(fs) != 0 {
			t.Errorf("CB503 findings = %+v, want none (volatile ARGs are declared late)", fs)
		}
	})
	t.Run("go-gitea__gitea has no CB500", func(t *testing.T) {
		if fs := findingsWith(readCorpusReport(t, "go-gitea__gitea"), "CB500"); len(fs) != 0 {
			t.Errorf("CB500 findings = %+v, want none (manifests are copied first)", fs)
		}
	})
	t.Run("etcd-io__etcd has no CB502 on its digest-pinned FROM", func(t *testing.T) {
		r := readCorpusReport(t, "etcd-io__etcd")
		for _, f := range findingsWith(r, "CB502") {
			if f.Location.Line == fromLine(t, "etcd-io__etcd") {
				t.Errorf("CB502 on the digest-pinned FROM: %+v", f)
			}
		}
	})
	t.Run("tailscale__tailscale has CB501", func(t *testing.T) {
		if fs := findingsWith(readCorpusReport(t, "tailscale__tailscale"), "CB501"); len(fs) == 0 {
			t.Error("no CB501 finding, want one (COPY . . without an ignore file)")
		}
	})
	t.Run("docker-library__python has a CB502 note", func(t *testing.T) {
		fs := findingsWith(readCorpusReport(t, "docker-library__python"), "CB502")
		if !slices.ContainsFunc(fs, func(f report.Finding) bool { return f.Severity == report.SeverityNote }) {
			t.Errorf("CB502 findings = %+v, want a note", fs)
		}
	})
	t.Run("home-assistant__core has no CB502 for ${BUILD_FROM}", func(t *testing.T) {
		for _, f := range findingsWith(readCorpusReport(t, "home-assistant__core"), "CB502") {
			if strings.Contains(string(f.Evidence), "BUILD_FROM") || strings.Contains(f.Summary, "BUILD_FROM") {
				t.Errorf("CB502 for the unresolvable ${BUILD_FROM}: %+v", f)
			}
		}
	})
	t.Run("omerozkilic__cacheblame has zero findings", func(t *testing.T) {
		if r := readCorpusReport(t, "omerozkilic__cacheblame"); len(r.Findings) != 0 {
			t.Errorf("findings = %+v, want none", r.Findings)
		}
	})
}

// fromLine returns the line of the first digest-pinned FROM in the named
// fixture's Dockerfile.
func fromLine(t *testing.T, name string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(corpusRoot, name, "Dockerfile")) //nolint:gosec // name is a fixed fixture name
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(l)), "FROM ") && strings.Contains(l, "@sha256:") {
			return i + 1
		}
	}
	t.Fatalf("%s: no digest-pinned FROM", name)
	return 0
}

// argDecl is one ARG default in a Dockerfile.
type argDecl struct {
	key, value string // value with surrounding quotes removed
	start, end int    // 1-based lines of the ARG instruction
}

// argDecls returns every ARG default declared in src.
func argDecls(t *testing.T, src []byte) []argDecl {
	t.Helper()
	res, err := parser.Parse(bytes.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	var out []argDecl
	for _, node := range res.AST.Children {
		if !strings.EqualFold(node.Value, "arg") {
			continue
		}
		v, err := instructions.ParseInstruction(node)
		if err != nil {
			t.Fatalf("line %d: %v", node.StartLine, err)
		}
		c, ok := v.(*instructions.ArgCommand)
		if !ok {
			t.Fatalf("line %d: ARG parsed as %T", node.StartLine, v)
		}
		for _, a := range c.Args {
			if a.Value != nil && unquote(*a.Value) != "" {
				out = append(out, argDecl{key: a.Key, value: unquote(*a.Value), start: node.StartLine, end: node.EndLine})
			}
		}
	}
	return out
}

// unquote removes one pair of matching surrounding quotes from v. BuildKit
// keeps them in the parsed ARG value and removes them on expansion.
func unquote(v string) string {
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}

// readFixtureFile reads name from a corpus fixture directory.
func readFixtureFile(t *testing.T, dir, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // dir lies inside the corpus
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestCorpusGoldensHaveNoArgValues fails when a golden report contains the
// default value of an ARG declared in its Dockerfile: reports never print
// build-arg values (CLAUDE.md rule 8, design D8). A value that the
// Dockerfile also spells out outside ARG instructions (for example "alpine"
// in "FROM alpine:${ALPINE_VERSION}") may be shown as written, and a
// default that is itself a variable reference (it contains "$") is not a
// value, so neither is checked here; TestCorpusReportsHideArgValues covers
// them too.
func TestCorpusGoldensHaveNoArgValues(t *testing.T) {
	checked := 0
	for _, dir := range corpusFixtures(t) {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			src := readFixtureFile(t, dir, "Dockerfile")
			decls := argDecls(t, src)
			lines := strings.Split(string(src), "\n")
			for _, d := range decls {
				for i := d.start - 1; i < d.end && i < len(lines); i++ {
					lines[i] = ""
				}
			}
			rest := strings.Join(lines, "\n")
			var doc any
			if err := json.Unmarshal(readFixtureFile(t, dir, expectedFile), &doc); err != nil {
				t.Fatal(err)
			}
			strs := jsonStrings(doc)
			for _, d := range decls {
				if strings.Contains(d.value, "$") || containsToken(rest, d.value) {
					continue
				}
				checked++
				for _, s := range strs {
					if containsToken(s, d.value) {
						t.Errorf("%s contains the default of ARG %s (line %d) in %q", expectedFile, d.key, d.start, s)
					}
				}
			}
		})
	}
	if checked == 0 {
		t.Fatal("no ARG defaults checked; the scan would prove nothing")
	}
}

// sentinel is the prefix of the stand-in values TestCorpusReportsHideArgValues
// writes into ARG defaults.
const sentinel = "cbsecretvalue"

// TestCorpusReportsHideArgValues replaces every ARG default in each corpus
// Dockerfile with a unique sentinel, lints the result in every format and
// fails if a sentinel reaches the output.
func TestCorpusReportsHideArgValues(t *testing.T) {
	total := 0
	for _, dir := range corpusFixtures(t) {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			src := readFixtureFile(t, dir, "Dockerfile")
			decls := argDecls(t, src)
			redacted, n := replaceArgDefaults(string(src), decls)
			if n != len(decls) {
				t.Fatalf("replaced %d of %d ARG defaults", n, len(decls))
			}
			total += n
			if strings.Count(redacted, sentinel) != n {
				t.Fatalf("redacted Dockerfile has %d sentinels, want %d", strings.Count(redacted, sentinel), n)
			}
			if got := argDecls(t, []byte(redacted)); len(got) != len(decls) {
				t.Fatalf("redacted Dockerfile has %d ARG defaults, want %d", len(got), len(decls))
			}
			work := t.TempDir()
			files := map[string][]byte{"Dockerfile": []byte(redacted)}
			if data, err := os.ReadFile(filepath.Join(dir, ".dockerignore")); err == nil { //nolint:gosec // dir lies inside the corpus
				files[".dockerignore"] = data
			}
			for name, data := range files {
				if err := os.WriteFile(filepath.Join(work, name), data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			t.Chdir(work)
			for _, format := range []string{"text", "json", "sarif"} {
				var stdout, stderr bytes.Buffer
				if code := cli.Run(info, []string{"lint", "--format", format, "."}, &stdout, &stderr); code != 0 {
					t.Errorf("%s: exit = %d (stderr %q)", format, code, stderr.String())
				}
				for _, out := range []string{stdout.String(), stderr.String()} {
					if i := strings.Index(out, sentinel); i >= 0 {
						t.Errorf("%s: output contains an ARG default: %q", format, out[max(0, i-80):min(len(out), i+40)])
					}
				}
			}
		})
	}
	if total == 0 {
		t.Fatal("no ARG defaults replaced; the check would prove nothing")
	}
}

// replaceArgDefaults rewrites the default of every declaration in decls to a
// unique sentinel value and returns the new source and the number of
// defaults replaced. Quoted defaults keep their quotes.
func replaceArgDefaults(src string, decls []argDecl) (string, int) {
	lines := strings.SplitAfter(src, "\n")
	n := 0
	for _, d := range decls {
		if d.start < 1 || d.end > len(lines) {
			continue
		}
		text := strings.Join(lines[d.start-1:d.end], "")
		i := keyIndex(text, d.key+"=")
		if i < 0 {
			continue
		}
		vs := i + len(d.key) + 1
		ve := vs
		if vs < len(text) && (text[vs] == '"' || text[vs] == '\'') {
			q := text[vs]
			vs++
			ve = vs
			for ve < len(text) && text[ve] != q {
				ve++
			}
		} else {
			for ve < len(text) && !strings.ContainsRune(" \t\r\n", rune(text[ve])) {
				ve++
			}
		}
		n++
		text = text[:vs] + fmt.Sprintf("%s%d", sentinel, n) + text[ve:]
		// Put the instruction back on its first line and blank the rest, so
		// that later line numbers do not move.
		lines[d.start-1] = text
		for i := d.start; i < d.end; i++ {
			lines[i] = ""
		}
	}
	return strings.Join(lines, ""), n
}

// keyIndex returns the index of key in text where it starts a word, or -1.
func keyIndex(text, key string) int {
	for i := 0; ; {
		j := strings.Index(text[i:], key)
		if j < 0 {
			return -1
		}
		if k := i + j; k == 0 || strings.ContainsRune(" \t\n", rune(text[k-1])) {
			return k
		}
		i += j + 1
	}
}

// jsonStrings returns every string value (not key) in a decoded JSON
// document.
func jsonStrings(v any) []string {
	switch v := v.(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, e := range v {
			out = append(out, jsonStrings(e)...)
		}
		return out
	case map[string]any:
		var out []string
		for _, e := range v {
			out = append(out, jsonStrings(e)...)
		}
		return out
	}
	return nil
}

// containsToken reports whether v occurs in s and is not part of a longer
// word: the characters around it (if any) are not letters, digits, "_" or
// ".". A short default such as "1" therefore does not match inside "CB501"
// or "1.25", while "1.25" still matches inside "golang:1.25-alpine".
func containsToken(s, v string) bool {
	for i := 0; ; {
		j := strings.Index(s[i:], v)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(v)
		if boundary(s, start-1) && boundary(s, end) {
			return true
		}
		i = start + 1
	}
}

func boundary(s string, i int) bool {
	if i < 0 || i >= len(s) {
		return true
	}
	c := rune(s[i])
	return !unicode.IsLetter(c) && !unicode.IsDigit(c) && c != '_' && c != '.'
}
