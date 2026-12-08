package lint

import (
	"reflect"
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/report"
)

func TestContextSources(t *testing.T) {
	f := parse(t, `FROM golang:1.27 AS build
COPY --from=build /out /out
ADD https://example.com/a.tar.gz /a.tar.gz
ADD git@github.com:example/repo.git /repo
ADD https://github.com/example/repo.git#main /repo2
COPY <<EOT /etc/config
hello
EOT
COPY go.mod go.sum ./
ADD src/ /src/
`)
	var got []string
	for _, s := range contextSources(&f.Stages[0]) {
		got = append(got, s.Path)
		if s.Stage != &f.Stages[0] || s.Instr == nil || s.Instr.Copy == nil {
			t.Errorf("source %q lacks its stage or instruction", s.Path)
		}
	}
	want := []string{"go.mod", "go.sum", "src/"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("contextSources = %q, want %q", got, want)
	}
}

func TestWholeContext(t *testing.T) {
	for src, want := range map[string]bool{
		".": true, "./": true, "*": true, "./*": true,
		"src": false, "./src": false, "*.go": false, "": false,
	} {
		if got := wholeContext(src); got != want {
			t.Errorf("wholeContext(%q) = %v, want %v", src, got, want)
		}
	}
}

func TestIncludes(t *testing.T) {
	tests := []struct {
		dockerfile string
		path       string
		want       bool
	}{
		{"FROM a\nCOPY . .\n", ".git", true},
		{"FROM a\nCOPY ./* /app/\n", "node_modules", true},
		{"FROM a\nCOPY src/ /app\n", "src/coverage", true},
		{"FROM a\nCOPY ./src /app\n", "src/coverage", true},
		{"FROM a\nCOPY src/ /app\n", "coverage", false},
		{"FROM a\nCOPY src/ /app\n", "srcx/coverage", false},
		{"FROM a\nCOPY $DIR /app\n", ".git", false},
		{"FROM a\nCOPY ${DIR} /app\n", ".git", false},
		{"FROM a\nCOPY --exclude=.git/ . .\n", ".git", false},
		{"FROM a\nCOPY --exclude=.git/ . .\n", "node_modules", true},
		{"FROM a\nCOPY --exclude=coverage src/ /app\n", "src/coverage", false},
	}
	for _, tt := range tests {
		f := parse(t, tt.dockerfile)
		srcs := contextSources(&f.Stages[0])
		if len(srcs) != 1 {
			t.Fatalf("%q: %d sources, want 1", tt.dockerfile, len(srcs))
		}
		got, err := includes(srcs[0], tt.path)
		if err != nil {
			t.Fatalf("%q: includes(%q): %v", tt.dockerfile, tt.path, err)
		}
		if got != tt.want {
			t.Errorf("%q: includes(%q) = %v, want %v", tt.dockerfile, tt.path, got, tt.want)
		}
	}
}

func TestNewFinding(t *testing.T) {
	loc := report.Location{File: "Dockerfile", Line: 2, EndLine: 2}
	got := newFinding("CB501", report.SeverityNote, loc)
	want := report.Finding{
		Code:       "CB501",
		Title:      "Missing .dockerignore",
		Severity:   report.SeverityNote,
		Confidence: report.ConfidencePossible,
		Location:   loc,
		Docs:       "https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB501.md",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("newFinding = %+v\nwant         %+v", got, want)
	}
}

func TestInstrLocation(t *testing.T) {
	f := parse(t, "FROM a\nCOPY . \\\n  /app\n")
	got := instrLocation(f, &f.Stages[0].Instructions[0])
	want := report.Location{File: "Dockerfile", Line: 2, EndLine: 3}
	if got != want {
		t.Errorf("instrLocation = %+v, want %+v", got, want)
	}
}
