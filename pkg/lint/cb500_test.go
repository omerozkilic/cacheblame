package lint

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

type cb500Evidence struct {
	Copy    string `json:"copy"`
	Install struct {
		Ecosystem string `json:"ecosystem"`
		Command   string `json:"command"`
	} `json:"install"`
	Manifests []string `json:"manifests"`
}

func evidence500(t *testing.T, f report.Finding) cb500Evidence {
	t.Helper()
	var ev cb500Evidence
	if err := json.Unmarshal(f.Evidence, &ev); err != nil {
		t.Fatalf("evidence %s: %v", f.Evidence, err)
	}
	return ev
}

func onlyCB500(t *testing.T, r *report.Report) report.Finding {
	t.Helper()
	fs := findingsWithCode(r, "CB500")
	if len(fs) != 1 {
		t.Fatalf("CB500 findings = %+v, want exactly one", fs)
	}
	return fs[0]
}

func noCB500(t *testing.T, r *report.Report) {
	t.Helper()
	if fs := findingsWithCode(r, "CB500"); len(fs) != 0 {
		t.Fatalf("CB500 findings = %+v, want none", fs)
	}
}

var npmContext = fstest.MapFS{
	"package.json":      file("{}"),
	"package-lock.json": file("{}"),
	"src/index.js":      file("x"),
}

const reorderDescription = "Copy only the dependency manifests, install, then copy the rest"

func TestCB500Npm(t *testing.T) {
	src := "FROM node:24-slim\nWORKDIR /app\nCOPY . .\nRUN npm ci\nRUN npm run build\n"
	f := onlyCB500(t, run(t, newInput(t, src, npmContext)))

	if f.Severity != report.SeverityWarning || f.Confidence != report.ConfidencePossible {
		t.Errorf("severity, confidence = %q, %q", f.Severity, f.Confidence)
	}
	if f.Title != "Whole build context copied before dependency install" ||
		f.Docs != "https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB500.md" {
		t.Errorf("title, docs = %q, %q", f.Title, f.Docs)
	}
	if want := (report.Location{File: "Dockerfile", Line: 3, EndLine: 3}); f.Location != want {
		t.Errorf("location = %+v, want %+v", f.Location, want)
	}
	wantRelated := []report.Location{{File: "Dockerfile", Line: 4, EndLine: 4, Role: "invalidated-step"}}
	if !reflect.DeepEqual(f.Related, wantRelated) {
		t.Errorf("related = %+v, want %+v", f.Related, wantRelated)
	}
	if want := "COPY . . on line 3 precedes 'npm ci' on line 4; any source change reinstalls dependencies"; f.Summary != want {
		t.Errorf("summary = %q, want %q", f.Summary, want)
	}
	ev := evidence500(t, f)
	if ev.Copy != "COPY . ." || ev.Install.Ecosystem != "npm" || ev.Install.Command != "npm ci" ||
		!reflect.DeepEqual(ev.Manifests, []string{"package.json", "package-lock.json"}) {
		t.Errorf("evidence = %+v", ev)
	}
	wantFix := &report.Fix{
		Kind:        report.FixReorderCopy,
		Description: reorderDescription,
		Edits: []report.Edit{
			{File: "Dockerfile", StartLine: 3, EndLine: 3, Replacement: []string{
				"COPY package.json package-lock.json ./", "RUN npm ci", "COPY . .",
			}},
			{File: "Dockerfile", StartLine: 4, EndLine: 4, Replacement: []string{}},
		},
	}
	if !reflect.DeepEqual(f.Fix, wantFix) {
		t.Errorf("fix = %+v, want %+v", f.Fix, wantFix)
	}
}

func TestCB500KeepsCopyFlagsAndAddsTrailingSlash(t *testing.T) {
	ctx := fstest.MapFS{"go.mod": file("module x"), "go.sum": file(""), "main.go": file("package main")}
	src := "FROM golang:1.27\nADD --chown=app:app --chmod=644 --link . /src\nRUN \\\n  go mod download\n"
	f := onlyCB500(t, run(t, newInput(t, src, ctx)))
	want := []report.Edit{
		{File: "Dockerfile", StartLine: 2, EndLine: 2, Replacement: []string{
			"COPY --chown=app:app --chmod=644 --link go.mod go.sum /src/",
			"RUN \\", "  go mod download",
			"ADD --chown=app:app --chmod=644 --link . /src",
		}},
		{File: "Dockerfile", StartLine: 3, EndLine: 4, Replacement: []string{}},
	}
	if f.Fix == nil || f.Fix.Kind != report.FixReorderCopy || !reflect.DeepEqual(f.Fix.Edits, want) {
		t.Errorf("fix = %+v, want edits %+v", f.Fix, want)
	}
	if want := (report.Location{File: "Dockerfile", Line: 3, EndLine: 4, Role: "invalidated-step"}); len(f.Related) != 1 || f.Related[0] != want {
		t.Errorf("related = %+v, want %+v", f.Related, want)
	}
}

func TestCB500ManifestsFirst(t *testing.T) {
	src := "FROM node:24-slim\nWORKDIR /app\nCOPY package.json package-lock.json ./\nRUN npm ci\nCOPY . .\nRUN npm ci\n"
	noCB500(t, run(t, newInput(t, src, npmContext)))
}

func TestCB500GoManifestsFirst(t *testing.T) {
	ctx := fstest.MapFS{"go.mod": file("module x"), "go.sum": file("")}
	src := "FROM golang:1.27\nWORKDIR /src\nCOPY go.mod go.sum ./\nRUN go mod download\nCOPY . .\nRUN go build -o /out/app .\n"
	noCB500(t, run(t, newInput(t, src, ctx)))
}

func TestCB500BuildOnly(t *testing.T) {
	src := "FROM node:24-slim\nWORKDIR /app\nCOPY . .\nRUN yarn build\nRUN npm run test\n"
	noCB500(t, run(t, newInput(t, src, npmContext)))
}

func TestCB500MixedRunIsManual(t *testing.T) {
	src := "FROM node:24-slim\nWORKDIR /app\nCOPY . .\nRUN npm ci && npm run build\n"
	f := onlyCB500(t, run(t, newInput(t, src, npmContext)))
	want := &report.Fix{Kind: report.FixManual, Description: reorderDescription}
	if !reflect.DeepEqual(f.Fix, want) {
		t.Errorf("fix = %+v, want %+v", f.Fix, want)
	}
	if ev := evidence500(t, f); ev.Install.Command != "npm ci" {
		t.Errorf("evidence = %+v", ev)
	}
}

func TestCB500NoManifestIsManual(t *testing.T) {
	src := "FROM node:24-slim\nWORKDIR /app\nCOPY . .\nRUN npm ci\n"
	f := onlyCB500(t, run(t, newInput(t, src, fstest.MapFS{"src/index.js": file("x")})))
	want := &report.Fix{Kind: report.FixManual, Description: reorderDescription}
	if !reflect.DeepEqual(f.Fix, want) {
		t.Errorf("fix = %+v, want %+v", f.Fix, want)
	}
	if ev := evidence500(t, f); ev.Manifests == nil || len(ev.Manifests) != 0 {
		t.Errorf("manifests = %#v, want []", ev.Manifests)
	}
}

func TestCB500UnreadableContextIsManual(t *testing.T) {
	src := "FROM node:24-slim\nWORKDIR /app\nCOPY . .\nRUN npm ci\n"
	f := onlyCB500(t, run(t, newInput(t, src, nil)))
	if f.Fix == nil || f.Fix.Kind != report.FixManual || len(f.Fix.Edits) != 0 {
		t.Errorf("fix = %+v, want manual", f.Fix)
	}
}

func TestCB500IgnoredManifestNotListed(t *testing.T) {
	in := newInput(t, "FROM node:24-slim\nWORKDIR /app\nCOPY . .\nRUN npm ci\n", npmContext)
	ig, err := buildcontext.LoadIgnore(".dockerignore", []byte("package-lock.json\n"))
	if err != nil {
		t.Fatal(err)
	}
	in.Ignore = ig
	f := onlyCB500(t, run(t, in))
	if ev := evidence500(t, f); !reflect.DeepEqual(ev.Manifests, []string{"package.json"}) {
		t.Errorf("manifests = %v, want [package.json]", ev.Manifests)
	}
}

func TestCB500HeredocRun(t *testing.T) {
	src := "# syntax=docker/dockerfile:1\nFROM node:24-slim\nWORKDIR /app\nCOPY . .\nRUN <<EOF\nnpm ci\nEOF\n"
	f := onlyCB500(t, run(t, newInput(t, src, npmContext)))
	want := []report.Edit{
		{File: "Dockerfile", StartLine: 4, EndLine: 4, Replacement: []string{
			"COPY package.json package-lock.json ./", "RUN <<EOF", "npm ci", "EOF", "COPY . .",
		}},
		{File: "Dockerfile", StartLine: 5, EndLine: 7, Replacement: []string{}},
	}
	if f.Fix == nil || !reflect.DeepEqual(f.Fix.Edits, want) {
		t.Errorf("fix = %+v, want edits %+v", f.Fix, want)
	}
}

func TestCB500OtherStage(t *testing.T) {
	src := "FROM node:24-slim AS src\nCOPY . /app\nFROM node:24-slim\nWORKDIR /app\nRUN npm ci\n"
	noCB500(t, run(t, newInput(t, src, npmContext)))
}

func TestCB500DirectorySourceWithManifest(t *testing.T) {
	ctx := fstest.MapFS{
		"web/package.json": file("{}"),
		"web/yarn.lock":    file(""),
		"web/src/a.js":     file("x"),
		"docs/readme.md":   file("x"),
	}
	src := "FROM node:24-slim\nWORKDIR /app\nCOPY docs /docs\nCOPY web/ .\nRUN yarn --frozen-lockfile\n"
	f := onlyCB500(t, run(t, newInput(t, src, ctx)))
	if f.Location.Line != 4 {
		t.Errorf("location = %+v, want line 4", f.Location)
	}
	ev := evidence500(t, f)
	if ev.Install.Ecosystem != "yarn" || !reflect.DeepEqual(ev.Manifests, []string{"package.json", "yarn.lock"}) {
		t.Errorf("evidence = %+v", ev)
	}
	want := []string{"COPY web/package.json web/yarn.lock ./", "RUN yarn --frozen-lockfile", "COPY web/ ."}
	if f.Fix == nil || len(f.Fix.Edits) != 2 || !reflect.DeepEqual(f.Fix.Edits[0].Replacement, want) {
		t.Errorf("fix = %+v, want first replacement %q", f.Fix, want)
	}
}

func TestCB500PipRequirementsInSubdirectory(t *testing.T) {
	ctx := fstest.MapFS{"requirements/prod.txt": file("flask"), "app.py": file("")}
	src := "FROM python:3.13\nWORKDIR /app\nCOPY . .\nRUN pip install -r requirements/prod.txt\n"
	f := onlyCB500(t, run(t, newInput(t, src, ctx)))
	if ev := evidence500(t, f); !reflect.DeepEqual(ev.Manifests, []string{"requirements/prod.txt"}) {
		t.Errorf("manifests = %v", ev.Manifests)
	}
	if f.Fix == nil || len(f.Fix.Edits) != 2 || f.Fix.Edits[0].Replacement[0] != "COPY requirements/prod.txt ./requirements/" {
		t.Errorf("fix = %+v", f.Fix)
	}
}

func TestCB500DotnetGlobManifests(t *testing.T) {
	ctx := fstest.MapFS{"b.csproj": file(""), "a.sln": file(""), "a.csproj": file(""), "Program.cs": file("")}
	src := "FROM mcr.microsoft.com/dotnet/sdk:9.0\nWORKDIR /src\nCOPY . .\nRUN dotnet restore\n"
	f := onlyCB500(t, run(t, newInput(t, src, ctx)))
	if ev := evidence500(t, f); !reflect.DeepEqual(ev.Manifests, []string{"a.csproj", "b.csproj", "a.sln"}) {
		t.Errorf("manifests = %v", ev.Manifests)
	}
}

func TestCB500VariableSourceIsNotBroad(t *testing.T) {
	src := "FROM node:24-slim\nARG DIR\nCOPY ${DIR} .\nRUN npm ci\n"
	noCB500(t, run(t, newInput(t, src, npmContext)))
}

func TestCB500NeverRevealsAssignmentValues(t *testing.T) {
	src := "FROM node:24-slim\nCOPY . .\nRUN NPM_TOKEN=s3cr3t-sentinel npm ci\n"
	r := run(t, newInput(t, src, npmContext))
	f := onlyCB500(t, r)
	if ev := evidence500(t, f); ev.Install.Command != "npm ci" {
		t.Errorf("command = %q", ev.Install.Command)
	}
	data, err := json.Marshal(f.Evidence)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "sentinel") || strings.Contains(f.Summary, "sentinel") {
		t.Errorf("finding reveals the assignment value: %s / %s", data, f.Summary)
	}
}
