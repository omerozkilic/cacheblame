package lint

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/omerozkilic/cacheblame/pkg/report"
)

type cb503Evidence struct {
	Arg          string `json:"arg"`
	AffectedRuns int    `json:"affectedRuns"`
}

func lint503(t *testing.T, src string) []report.Finding {
	t.Helper()
	r := run(t, newInput(t, src, fstest.MapFS{"go.mod": file("module x")}))
	return findingsWithCode(r, "CB503")
}

func evidence503(t *testing.T, f report.Finding) cb503Evidence {
	t.Helper()
	var ev cb503Evidence
	dec := json.NewDecoder(strings.NewReader(string(f.Evidence)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ev); err != nil {
		t.Fatalf("evidence %s: %v", f.Evidence, err)
	}
	return ev
}

const goExample = `FROM golang:1.27 AS build
ARG GIT_COMMIT
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -ldflags "-X main.commit=$GIT_COMMIT" -o /out/app .
`

// The plan's Step 1 says "two affected RUNs" for this example; by the rule's
// definition only "go mod download" is affected, because the "go build" RUN
// references $GIT_COMMIT itself (docs/codes/CB503.md: affectedRuns 1).
func TestCB503Fires(t *testing.T) {
	fs := lint503(t, goExample)
	if len(fs) != 1 {
		t.Fatalf("CB503 findings = %+v, want one", fs)
	}
	f := fs[0]
	if f.Severity != report.SeverityWarning || f.Confidence != report.ConfidencePossible {
		t.Errorf("severity, confidence = %q, %q", f.Severity, f.Confidence)
	}
	if f.Title != "Volatile ARG declared early" || f.Docs != "https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB503.md" {
		t.Errorf("title, docs = %q, %q", f.Title, f.Docs)
	}
	if want := (report.Location{File: "Dockerfile", Line: 2, EndLine: 2}); f.Location != want {
		t.Errorf("location = %+v, want %+v", f.Location, want)
	}
	wantRel := []report.Location{{File: "Dockerfile", Line: 5, EndLine: 5, Role: "invalidated-step"}}
	if !reflect.DeepEqual(f.Related, wantRel) {
		t.Errorf("related = %+v, want %+v", f.Related, wantRel)
	}
	if want := "ARG GIT_COMMIT on line 2 is declared before 1 RUN instruction(s) that do not reference it; they rerun whenever its value changes"; f.Summary != want {
		t.Errorf("summary = %q, want %q", f.Summary, want)
	}
	if ev := evidence503(t, f); ev != (cb503Evidence{Arg: "GIT_COMMIT", AffectedRuns: 1}) {
		t.Errorf("evidence = %+v", ev)
	}
	wantFix := &report.Fix{
		Kind:        report.FixMoveArgLater,
		Safe:        false,
		Description: "Move ARG GIT_COMMIT to just before line 7",
		Edits: []report.Edit{
			{File: "Dockerfile", StartLine: 2, EndLine: 2, Replacement: []string{}},
			{File: "Dockerfile", StartLine: 7, EndLine: 7, Replacement: []string{
				"ARG GIT_COMMIT",
				`RUN go build -ldflags "-X main.commit=$GIT_COMMIT" -o /out/app .`,
			}},
		},
	}
	if !reflect.DeepEqual(f.Fix, wantFix) {
		t.Errorf("fix = %+v, want %+v", f.Fix, wantFix)
	}
}

func TestCB503LateDeclaration(t *testing.T) {
	src := "FROM alpine:3.22\nRUN apk add curl\nARG BUILD_ID\nARG COMMIT_SHA\n" +
		"ENV BUILD_ID=${BUILD_ID}\nLABEL commit=$COMMIT_SHA\nCMD [\"/app\"]\n"
	if fs := lint503(t, src); len(fs) != 0 {
		t.Errorf("CB503 findings = %+v, want none", fs)
	}
}

func TestCB503Unreferenced(t *testing.T) {
	src := "FROM alpine:3.22\nARG BUILD_DATE\nRUN apk add curl\nCOPY . /src\nRUN make \\\n  all\n"
	fs := lint503(t, src)
	if len(fs) != 1 {
		t.Fatalf("CB503 findings = %+v, want one", fs)
	}
	f := fs[0]
	wantRel := []report.Location{
		{File: "Dockerfile", Line: 3, EndLine: 3, Role: "invalidated-step"},
		{File: "Dockerfile", Line: 5, EndLine: 6, Role: "invalidated-step"},
	}
	if !reflect.DeepEqual(f.Related, wantRel) {
		t.Errorf("related = %+v, want %+v", f.Related, wantRel)
	}
	if ev := evidence503(t, f); ev.AffectedRuns != 2 {
		t.Errorf("evidence = %+v", ev)
	}
	wantEdits := []report.Edit{
		{File: "Dockerfile", StartLine: 2, EndLine: 2, Replacement: []string{}},
		{File: "Dockerfile", StartLine: 5, EndLine: 6, Replacement: []string{"ARG BUILD_DATE", "RUN make \\", "  all"}},
	}
	if f.Fix == nil || f.Fix.Description != "Move ARG BUILD_DATE to just before line 5" || !reflect.DeepEqual(f.Fix.Edits, wantEdits) {
		t.Errorf("fix = %+v", f.Fix)
	}
}

func TestCB503ReferenceForms(t *testing.T) {
	for _, ref := range []string{"$CACHEBUST", "${CACHEBUST}", "${CACHEBUST:-x}", "${CACHEBUST-x}"} {
		src := "FROM alpine:3.22\nARG CACHEBUST\nRUN echo " + ref + "\n"
		if fs := lint503(t, src); len(fs) != 0 {
			t.Errorf("%s: CB503 findings = %+v, want none", ref, fs)
		}
	}
	// Not references: a longer name, or a different case.
	for _, ref := range []string{"$CACHEBUSTER", "${CACHEBUST_X}", "$cachebust"} {
		src := "FROM alpine:3.22\nARG CACHEBUST\nRUN echo " + ref + "\n"
		if fs := lint503(t, src); len(fs) != 1 {
			t.Errorf("%s: CB503 findings = %+v, want one", ref, fs)
		}
	}
}

func TestCB503CaseInsensitiveName(t *testing.T) {
	fs := lint503(t, "FROM alpine:3.22\nARG git_commit\nRUN apk add curl\nRUN echo $git_commit\n")
	if len(fs) != 1 || evidence503(t, fs[0]).Arg != "git_commit" {
		t.Errorf("CB503 findings = %+v, want one for git_commit", fs)
	}
}

func TestCB503VersionNamesIgnored(t *testing.T) {
	src := "FROM golang:1.27\nARG GITEA_VERSION\nRUN apk add git\nRUN go mod download\n"
	if fs := lint503(t, src); len(fs) != 0 {
		t.Errorf("CB503 findings = %+v, want none", fs)
	}
}

func TestCB503MetaArgIgnored(t *testing.T) {
	src := "ARG GIT_COMMIT\nFROM alpine:3.22\nRUN apk add curl\n"
	if fs := lint503(t, src); len(fs) != 0 {
		t.Errorf("CB503 findings = %+v, want none", fs)
	}
}

func TestCB503ScopedToStage(t *testing.T) {
	src := "FROM alpine:3.22 AS a\nARG GIT_COMMIT\nLABEL c=$GIT_COMMIT\nFROM alpine:3.22\nRUN apk add curl\n"
	if fs := lint503(t, src); len(fs) != 0 {
		t.Errorf("CB503 findings = %+v, want none", fs)
	}
}

func TestCB503ArgWithDefaultHasManualFix(t *testing.T) {
	src := "FROM alpine:3.22\nARG GIT_COMMIT=c0ffee-sentinel\nRUN apk add curl\nRUN echo $GIT_COMMIT\n"
	fs := lint503(t, src)
	if len(fs) != 1 {
		t.Fatalf("CB503 findings = %+v, want one", fs)
	}
	f := fs[0]
	want := &report.Fix{Kind: report.FixManual, Description: "Move ARG GIT_COMMIT to just before line 4"}
	if !reflect.DeepEqual(f.Fix, want) {
		t.Errorf("fix = %+v, want %+v", f.Fix, want)
	}
	data, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "c0ffee") {
		t.Errorf("finding leaks the default value: %s", data)
	}
}

func TestCB503MultiNameArgHasManualFix(t *testing.T) {
	fs := lint503(t, "FROM alpine:3.22\nARG GIT_COMMIT BUILD_DATE\nRUN apk add curl\n")
	if len(fs) != 2 {
		t.Fatalf("CB503 findings = %+v, want two", fs)
	}
	for _, f := range fs {
		if f.Fix == nil || f.Fix.Kind != report.FixManual || len(f.Fix.Edits) != 0 {
			t.Errorf("fix = %+v, want manual", f.Fix)
		}
	}
}
