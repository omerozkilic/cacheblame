package lint

import (
	"encoding/json"
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

type cb010Evidence struct {
	Path  string `json:"path"`
	Class string `json:"class"`
}

func withIgnore(t *testing.T, in Input, file, src string) Input {
	t.Helper()
	ig, err := buildcontext.LoadIgnore(file, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	in.Ignore = ig
	return in
}

func cb010Paths(r *report.Report) []string {
	var out []string
	for _, f := range findingsWithCode(r, "CB010") {
		var ev cb010Evidence
		_ = json.Unmarshal(f.Evidence, &ev)
		out = append(out, ev.Path)
	}
	return out
}

func TestCB010GitIncluded(t *testing.T) {
	ctx := fstest.MapFS{".git/HEAD": file("ref: refs/heads/main"), "main.go": file("package main")}
	in := withIgnore(t, newInput(t, "FROM golang:1.27\nWORKDIR /src\nCOPY . .\n", ctx), ".dockerignore", "# deps\nnode_modules\n")
	r := run(t, in)
	fs := findingsWithCode(r, "CB010")
	if len(fs) != 1 {
		t.Fatalf("CB010 findings = %+v, want one", fs)
	}
	f := fs[0]
	if f.Severity != report.SeverityWarning || f.Confidence != report.ConfidencePossible {
		t.Errorf("severity, confidence = %q, %q", f.Severity, f.Confidence)
	}
	if f.Title != "Likely-ignorable path in the build context" || f.Docs != "https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB010.md" {
		t.Errorf("title, docs = %q, %q", f.Title, f.Docs)
	}
	if want := (report.Location{File: ".dockerignore", Line: 2, EndLine: 2}); f.Location != want {
		t.Errorf("location = %+v, want %+v", f.Location, want)
	}
	if want := []report.Location{{File: "Dockerfile", Line: 3, EndLine: 3, Role: "includes-path"}}; !reflect.DeepEqual(f.Related, want) {
		t.Errorf("related = %+v, want %+v", f.Related, want)
	}
	if want := ".git is part of the build context and not excluded by .dockerignore"; f.Summary != want {
		t.Errorf("summary = %q, want %q", f.Summary, want)
	}
	var ev cb010Evidence
	if err := json.Unmarshal(f.Evidence, &ev); err != nil || ev != (cb010Evidence{Path: ".git", Class: "vcs"}) {
		t.Errorf("evidence = %s (%v)", f.Evidence, err)
	}
	wantFix := &report.Fix{
		Kind:        report.FixDockerignoreAppend,
		Safe:        true,
		Description: `Add ".git" to .dockerignore`,
		File:        ".dockerignore",
		Lines:       []string{".git"},
		Edits:       []report.Edit{{File: ".dockerignore", StartLine: 2, EndLine: 2, Replacement: []string{"node_modules", ".git"}}},
	}
	if !reflect.DeepEqual(f.Fix, wantFix) {
		t.Errorf("fix = %+v, want %+v", f.Fix, wantFix)
	}
	if got := findingsWithCode(r, "CB501"); len(got) != 0 {
		t.Errorf("CB501 findings = %+v, want none", got)
	}
}

func TestCB010CoverageIsNote(t *testing.T) {
	ctx := fstest.MapFS{"coverage/lcov.info": file("x"), "node_modules/x/a.js": file("x")}
	in := withIgnore(t, newInput(t, "FROM node:24\nCOPY . .\n", ctx), ".dockerignore", ".git\n")
	fs := findingsWithCode(run(t, in), "CB010")
	if len(fs) != 2 {
		t.Fatalf("CB010 findings = %+v, want two", fs)
	}
	sev := map[string]report.Severity{}
	for _, f := range fs {
		var ev cb010Evidence
		if err := json.Unmarshal(f.Evidence, &ev); err != nil {
			t.Fatal(err)
		}
		sev[ev.Path] = f.Severity
	}
	want := map[string]report.Severity{"coverage": report.SeverityNote, "node_modules": report.SeverityWarning}
	if !reflect.DeepEqual(sev, want) {
		t.Errorf("severities = %v, want %v", sev, want)
	}
}

func TestCB010IgnoredPathsSkipped(t *testing.T) {
	ctx := fstest.MapFS{".git/HEAD": file("x"), "node_modules/x/a.js": file("x"), "app.log": file("x")}
	in := withIgnore(t, newInput(t, "FROM node:24\nCOPY . .\n", ctx), ".dockerignore", ".git\nnode_modules\n")
	if got := cb010Paths(run(t, in)); !reflect.DeepEqual(got, []string{"app.log"}) {
		t.Errorf("CB010 paths = %v, want [app.log]", got)
	}
}

func TestCB010CopyExclude(t *testing.T) {
	ctx := fstest.MapFS{".git/HEAD": file("x"), "main.go": file("x")}
	in := withIgnore(t, newInput(t, "# syntax=docker/dockerfile:1.19\nFROM golang:1.27\nCOPY --exclude=.git/ . .\n", ctx), ".dockerignore", "dist\n")
	if got := cb010Paths(run(t, in)); len(got) != 0 {
		t.Errorf("CB010 paths = %v, want none", got)
	}
}

func TestCB010SpecificCopies(t *testing.T) {
	ctx := fstest.MapFS{"coverage/lcov.info": file("x"), "src/main.go": file("x")}
	in := withIgnore(t, newInput(t, "FROM golang:1.27\nCOPY src/ /app\n", ctx), ".dockerignore", "dist\n")
	if got := cb010Paths(run(t, in)); len(got) != 0 {
		t.Errorf("CB010 paths = %v, want none", got)
	}
}

func TestCB010DirectoryHoldingCandidate(t *testing.T) {
	ctx := fstest.MapFS{"web/node_modules/x/a.js": file("x"), "web/index.js": file("x"), "node_modules/y/b.js": file("x")}
	in := withIgnore(t, newInput(t, "FROM node:24\nCOPY web/ /app\n", ctx), ".dockerignore", "dist\n")
	if got := cb010Paths(run(t, in)); !reflect.DeepEqual(got, []string{"web/node_modules"}) {
		t.Errorf("CB010 paths = %v, want [web/node_modules]", got)
	}
}

func TestCB010RelatedIsFirstIncludingCopy(t *testing.T) {
	src := "FROM golang:1.27 AS build\nCOPY go.mod ./\nCOPY . .\nFROM alpine\nCOPY . /app\n"
	in := withIgnore(t, newInput(t, src, fstest.MapFS{".git/HEAD": file("x")}), ".dockerignore", "dist\n")
	fs := findingsWithCode(run(t, in), "CB010")
	if len(fs) != 1 {
		t.Fatalf("CB010 findings = %+v, want one", fs)
	}
	if want := []report.Location{{File: "Dockerfile", Line: 3, EndLine: 3, Role: "includes-path"}}; !reflect.DeepEqual(fs[0].Related, want) {
		t.Errorf("related = %+v, want %+v", fs[0].Related, want)
	}
}

func TestCB010NoIgnoreFile(t *testing.T) {
	r := run(t, newInput(t, "FROM alpine\nCOPY . .\n", fstest.MapFS{".git/HEAD": file("x")}))
	if got := findingsWithCode(r, "CB010"); len(got) != 0 {
		t.Errorf("CB010 findings = %+v, want none (CB501 covers it)", got)
	}
}

func TestCB010ContextUnreadable(t *testing.T) {
	in := withIgnore(t, newInput(t, "FROM alpine\nCOPY . .\n", nil), ".dockerignore", "dist\n")
	if got := findingsWithCode(run(t, in), "CB010"); len(got) != 0 {
		t.Errorf("CB010 findings = %+v, want none", got)
	}
}

func TestCB010AllowListIgnoreFile(t *testing.T) {
	ctx := fstest.MapFS{".git/HEAD": file("x"), "node_modules/x/a.js": file("x"), "src/main.go": file("x")}
	in := withIgnore(t, newInput(t, "FROM golang:1.27\nCOPY . .\n", ctx), ".dockerignore", "*\n!src\n")
	if got := cb010Paths(run(t, in)); len(got) != 0 {
		t.Errorf("CB010 paths = %v, want none", got)
	}
}

func TestCB010EmptyIgnoreFile(t *testing.T) {
	in := withIgnore(t, newInput(t, "FROM alpine\nCOPY . .\n", fstest.MapFS{".git/HEAD": file("x")}), "Dockerfile.dockerignore", "")
	fs := findingsWithCode(run(t, in), "CB010")
	if len(fs) != 1 {
		t.Fatalf("CB010 findings = %+v, want one", fs)
	}
	f := fs[0]
	if want := (report.Location{File: "Dockerfile.dockerignore", Line: 1, EndLine: 1}); f.Location != want {
		t.Errorf("location = %+v, want %+v", f.Location, want)
	}
	if want := ".git is part of the build context and not excluded by Dockerfile.dockerignore"; f.Summary != want {
		t.Errorf("summary = %q, want %q", f.Summary, want)
	}
	want := []report.Edit{{File: "Dockerfile.dockerignore", StartLine: 0, EndLine: 0, Replacement: []string{".git"}}}
	if f.Fix == nil || f.Fix.File != "Dockerfile.dockerignore" || !reflect.DeepEqual(f.Fix.Edits, want) {
		t.Errorf("fix = %+v, want edits %+v", f.Fix, want)
	}
}
