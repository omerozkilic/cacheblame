package buildcontext

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/moby/patternmatcher/ignorefile"
)

func TestIgnoreFileCandidatesOrder(t *testing.T) {
	tests := []struct {
		contextDir, dockerfile string
		want                   []string
	}{
		{".", "Dockerfile", []string{"Dockerfile.dockerignore", ".dockerignore"}},
		{"ctx", "build/app.Dockerfile", []string{"build/app.Dockerfile.dockerignore", "ctx/.dockerignore"}},
	}
	for _, tt := range tests {
		got := IgnoreFileCandidates(tt.contextDir, tt.dockerfile)
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("IgnoreFileCandidates(%q, %q) = %q, want %q", tt.contextDir, tt.dockerfile, got, tt.want)
		}
	}
}

func TestLoadIgnoreLineNumbers(t *testing.T) {
	src := []byte("\xEF\xBB\xBF# leading comment\n" + // 1
		"\n" + // 2
		"node_modules\n" + // 3
		"  !keep  \n" + // 4
		"/abs\n" + // 5
		"dir/\r\n" + // 6
		"#another\n" + // 7
		"   # not a comment\n" + // 8
		"   \n" + // 9
		"last") // 10

	ig, err := LoadIgnore(".dockerignore", src)
	if err != nil {
		t.Fatal(err)
	}
	want, err := ignorefile.ReadAll(bytes.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, p := range ig.Patterns {
		texts = append(texts, p.Text)
	}
	if !reflect.DeepEqual(texts, want) {
		t.Fatalf("pattern texts = %q, want %q", texts, want)
	}
	wantPatterns := []Pattern{
		{Text: "node_modules", Line: 3},
		{Text: "!keep", Line: 4, Exclusion: true},
		{Text: "abs", Line: 5},
		{Text: "dir", Line: 6},
		{Text: "# not a comment", Line: 8},
		{Text: "last", Line: 10},
	}
	if !reflect.DeepEqual(ig.Patterns, wantPatterns) {
		t.Errorf("Patterns = %+v, want %+v", ig.Patterns, wantPatterns)
	}
	if ig.File != ".dockerignore" {
		t.Errorf("File = %q", ig.File)
	}
	if len(ig.Lines) != 10 || ig.LastLine() != 10 {
		t.Errorf("len(Lines) = %d, LastLine() = %d, want 10", len(ig.Lines), ig.LastLine())
	}
	if ig.Lines[0] != "# leading comment" || ig.Lines[5] != "dir/" {
		t.Errorf("Lines[0] = %q, Lines[5] = %q: want BOM and CR stripped", ig.Lines[0], ig.Lines[5])
	}
}

func TestLoadIgnoreEmpty(t *testing.T) {
	ig, err := LoadIgnore(".dockerignore", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ig.LastLine() != 0 || len(ig.Patterns) != 0 {
		t.Errorf("LastLine() = %d, Patterns = %v, want 0 and none", ig.LastLine(), ig.Patterns)
	}
	if ex, err := ig.Excluded("anything"); err != nil || ex {
		t.Errorf("Excluded = %v, %v; want false, nil", ex, err)
	}
}

func TestLoadIgnoreInvalidPattern(t *testing.T) {
	if _, err := LoadIgnore(".dockerignore", []byte("ok\n[\n")); err == nil {
		t.Error("LoadIgnore with an invalid pattern: want error")
	}
}

func TestExcludedParentMatch(t *testing.T) {
	tests := []struct {
		src  string
		path string
		want bool
	}{
		{"node_modules\n", "node_modules/a/b", true},
		{"node_modules\n", "src/main.go", false},
		{"*\n!src\n", ".git", true},
		{"*\n!src\n", "src/main.go", false},
	}
	for _, tt := range tests {
		ig, err := LoadIgnore(".dockerignore", []byte(tt.src))
		if err != nil {
			t.Fatal(err)
		}
		got, err := ig.Excluded(tt.path)
		if err != nil {
			t.Fatal(err)
		}
		if got != tt.want {
			t.Errorf("%q: Excluded(%q) = %v, want %v", tt.src, tt.path, got, tt.want)
		}
	}
}

func TestExcludedNilReceiver(t *testing.T) {
	var ig *Ignore
	if ex, err := ig.Excluded(".git"); err != nil || ex {
		t.Errorf("nil Ignore: Excluded = %v, %v; want false, nil", ex, err)
	}
	if ig.LastLine() != 0 {
		t.Errorf("nil Ignore: LastLine() = %d, want 0", ig.LastLine())
	}
}

func TestExcludes(t *testing.T) {
	tests := []struct {
		patterns []string
		path     string
		want     bool
	}{
		{[]string{"*.md"}, "README.md", true},
		{[]string{"docs"}, "docs/a/b.txt", true},
		{[]string{"docs", "!docs/keep"}, "docs/keep/x", false},
		{nil, "x", false},
	}
	for _, tt := range tests {
		got, err := Excludes(tt.patterns, tt.path)
		if err != nil {
			t.Fatal(err)
		}
		if got != tt.want {
			t.Errorf("Excludes(%q, %q) = %v, want %v", tt.patterns, tt.path, got, tt.want)
		}
	}
	if _, err := Excludes([]string{"["}, "x"); err == nil {
		t.Error("Excludes with an invalid pattern: want error")
	}
}
