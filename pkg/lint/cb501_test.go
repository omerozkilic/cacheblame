package lint

import (
	"encoding/json"
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

type cb501Evidence struct {
	LookedFor  []string `json:"lookedFor"`
	Candidates []string `json:"candidates"`
}

func onlyCB501(t *testing.T, r *report.Report) report.Finding {
	t.Helper()
	fs := findingsWithCode(r, "CB501")
	if len(fs) != 1 {
		t.Fatalf("CB501 findings = %+v, want exactly one", fs)
	}
	return fs[0]
}

func evidence501(t *testing.T, f report.Finding) cb501Evidence {
	t.Helper()
	var ev cb501Evidence
	if err := json.Unmarshal(f.Evidence, &ev); err != nil {
		t.Fatalf("evidence %s: %v", f.Evidence, err)
	}
	return ev
}

func TestCB501WithCandidates(t *testing.T) {
	ctx := fstest.MapFS{
		".git/HEAD":           file("ref: refs/heads/main"),
		"node_modules/x/a.js": file("x"),
		"package.json":        file("{}"),
	}
	r := run(t, newInput(t, "FROM node:24\nWORKDIR /app\nCOPY . .\nRUN npm run build\n", ctx))
	f := onlyCB501(t, r)

	if f.Severity != report.SeverityWarning || f.Confidence != report.ConfidencePossible {
		t.Errorf("severity, confidence = %q, %q", f.Severity, f.Confidence)
	}
	if f.Title != "Missing .dockerignore" || f.Docs != "https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB501.md" {
		t.Errorf("title, docs = %q, %q", f.Title, f.Docs)
	}
	if want := (report.Location{File: "Dockerfile", Line: 3, EndLine: 3}); f.Location != want {
		t.Errorf("location = %+v, want %+v", f.Location, want)
	}
	if want := "no .dockerignore found; COPY . . on line 3 sends the whole build context"; f.Summary != want {
		t.Errorf("summary = %q, want %q", f.Summary, want)
	}
	wantEv := cb501Evidence{
		LookedFor:  []string{"Dockerfile.dockerignore", ".dockerignore"},
		Candidates: []string{".git", "node_modules"},
	}
	if ev := evidence501(t, f); !reflect.DeepEqual(ev, wantEv) {
		t.Errorf("evidence = %+v, want %+v", ev, wantEv)
	}
	lines := []string{".git", "node_modules"}
	wantFix := &report.Fix{
		Kind:        report.FixDockerignoreAppend,
		Safe:        true,
		Description: "Create .dockerignore excluding 2 path(s) found in the build context",
		File:        ".dockerignore",
		Lines:       lines,
		Edits:       []report.Edit{{File: ".dockerignore", Create: true, StartLine: 0, EndLine: 0, Replacement: lines}},
	}
	if !reflect.DeepEqual(f.Fix, wantFix) {
		t.Errorf("fix = %+v, want %+v", f.Fix, wantFix)
	}
	if r.Status != report.StatusFindings || r.Summary.BySeverity.Warning != 1 {
		t.Errorf("status, summary = %q, %+v", r.Status, r.Summary)
	}
}

func TestCB501FirstBroadSource(t *testing.T) {
	src := "FROM golang:1.27 AS build\nCOPY go.mod ./\nCOPY . .\nFROM alpine\nCOPY . /app\n"
	f := onlyCB501(t, run(t, newInput(t, src, fstest.MapFS{"go.mod": file("module x")})))
	if f.Location.Line != 3 {
		t.Errorf("location line = %d, want 3 (the first broad COPY)", f.Location.Line)
	}
}

func TestCB501DirectoryWithCandidate(t *testing.T) {
	ctx := fstest.MapFS{"web/node_modules/x/a.js": file("x"), "web/index.js": file("x")}
	f := onlyCB501(t, run(t, newInput(t, "FROM node:24\nCOPY web/ /app\n", ctx)))
	if f.Severity != report.SeverityWarning || f.Location.Line != 2 {
		t.Errorf("severity, line = %q, %d", f.Severity, f.Location.Line)
	}
	if want := "no .dockerignore found; COPY web/ /app on line 2 sends the whole build context"; f.Summary != want {
		t.Errorf("summary = %q, want %q", f.Summary, want)
	}
}

func TestCB501ContextDir(t *testing.T) {
	in := newInput(t, "FROM alpine\nCOPY . .\n", fstest.MapFS{".git/HEAD": file("x")})
	in.ContextDir = "services/api"
	f := onlyCB501(t, run(t, in))
	if f.Fix == nil || f.Fix.File != "services/api/.dockerignore" || f.Fix.Edits[0].File != "services/api/.dockerignore" {
		t.Errorf("fix = %+v, want file services/api/.dockerignore", f.Fix)
	}
	if want := "Create services/api/.dockerignore excluding 1 path(s) found in the build context"; f.Fix.Description != want {
		t.Errorf("description = %q, want %q", f.Fix.Description, want)
	}
}

func TestCB501NoCandidates(t *testing.T) {
	r := run(t, newInput(t, "FROM alpine\nCOPY . .\n", fstest.MapFS{"main.go": file("package main")}))
	f := onlyCB501(t, r)
	if f.Severity != report.SeverityNote {
		t.Errorf("severity = %q, want note", f.Severity)
	}
	wantFix := &report.Fix{Kind: report.FixManual, Description: "Create .dockerignore listing files the image does not need"}
	if !reflect.DeepEqual(f.Fix, wantFix) {
		t.Errorf("fix = %+v, want %+v", f.Fix, wantFix)
	}
	if ev := evidence501(t, f); ev.Candidates == nil || len(ev.Candidates) != 0 {
		t.Errorf("evidence candidates = %#v, want []", ev.Candidates)
	}
}

func TestCB501UnreadableContext(t *testing.T) {
	r := run(t, newInput(t, "FROM alpine\nCOPY . .\n", nil))
	f := onlyCB501(t, r)
	if f.Severity != report.SeverityNote {
		t.Errorf("severity = %q, want note", f.Severity)
	}
	lines := []string{".git"}
	wantFix := &report.Fix{
		Kind:        report.FixDockerignoreAppend,
		Safe:        true,
		Description: "Create .dockerignore excluding .git, a default because the build context could not be read",
		File:        ".dockerignore",
		Lines:       lines,
		Edits:       []report.Edit{{File: ".dockerignore", Create: true, Replacement: lines}},
	}
	if !reflect.DeepEqual(f.Fix, wantFix) {
		t.Errorf("fix = %+v, want %+v", f.Fix, wantFix)
	}
}

func TestCB501IgnoreExists(t *testing.T) {
	in := newInput(t, "FROM alpine\nCOPY . .\n", fstest.MapFS{".git/HEAD": file("x")})
	ig, err := buildcontext.LoadIgnore("Dockerfile.dockerignore", []byte("# empty\n"))
	if err != nil {
		t.Fatal(err)
	}
	in.Ignore = ig
	if fs := findingsWithCode(run(t, in), "CB501"); len(fs) != 0 {
		t.Errorf("CB501 findings = %+v, want none", fs)
	}
}

func TestCB501SpecificFilesOnly(t *testing.T) {
	ctx := fstest.MapFS{".git/HEAD": file("x"), "go.mod": file("module x"), "go.sum": file("")}
	if fs := findingsWithCode(run(t, newInput(t, "FROM golang:1.27\nCOPY go.mod go.sum ./\n", ctx)), "CB501"); len(fs) != 0 {
		t.Errorf("CB501 findings = %+v, want none", fs)
	}
}

func TestCB501CopyFromStage(t *testing.T) {
	src := "FROM golang:1.27 AS build\nRUN go build -o /out/app .\nFROM alpine\nCOPY --from=build . /app\n"
	if fs := findingsWithCode(run(t, newInput(t, src, fstest.MapFS{".git/HEAD": file("x")})), "CB501"); len(fs) != 0 {
		t.Errorf("CB501 findings = %+v, want none", fs)
	}
}
