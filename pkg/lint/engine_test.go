package lint

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/omerozkilic/cacheblame/internal/testutil/reportschema"
	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

var testTool = report.Tool{Name: "cacheblame", Version: "test"}

func parse(t *testing.T, src string) *dockerfile.File {
	t.Helper()
	f, err := dockerfile.Parse("Dockerfile", []byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return f
}

// newInput returns an Input for the Dockerfile src with the build context ctx
// (nil for an unreadable context) and no ignore file.
func newInput(t *testing.T, src string, ctx fstest.MapFS) Input {
	t.Helper()
	in := Input{
		Dockerfile:      parse(t, src),
		ContextDir:      ".",
		IgnoreLookedFor: buildcontext.IgnoreFileCandidates(".", "Dockerfile"),
	}
	if ctx != nil {
		in.Context = ctx
	}
	return in
}

// run runs the engine and checks that the JSON report validates against the
// report schema.
func run(t *testing.T, in Input) *report.Report {
	t.Helper()
	r, err := Run(context.Background(), in, Options{Tool: testTool})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	reportschema.Validate(t, data)
	return r
}

func findingsWithCode(r *report.Report, code string) []report.Finding {
	var out []report.Finding
	for _, f := range r.Findings {
		if f.Code == code {
			out = append(out, f)
		}
	}
	return out
}

func file(data string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(data)} }

func TestRunEmptyArrays(t *testing.T) {
	r := run(t, newInput(t, "FROM scratch\nCOPY app /app\n", fstest.MapFS{"app": file("x")}))
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"findings":[]`, `"notices":[]`, `"status":"clean"`, `"command":"lint"`} {
		if !bytes.Contains(data, []byte(want)) {
			t.Errorf("report lacks %s: %s", want, data)
		}
	}
	if r.Tool != testTool {
		t.Errorf("tool = %+v, want %+v", r.Tool, testTool)
	}
	want := report.Inputs{Context: ".", Dockerfile: "Dockerfile"}
	if !reflect.DeepEqual(r.Inputs, want) {
		t.Errorf("inputs = %+v, want %+v", r.Inputs, want)
	}
}

func TestRunInputs(t *testing.T) {
	in := newInput(t, "# syntax=docker/dockerfile:1.7\nFROM scratch\n", fstest.MapFS{})
	ig, err := buildcontext.LoadIgnore(".dockerignore", []byte(".git\n"))
	if err != nil {
		t.Fatal(err)
	}
	in.Ignore = ig
	r := run(t, in)
	want := report.Inputs{Context: ".", Dockerfile: "Dockerfile", IgnoreFile: ".dockerignore", Syntax: "docker/dockerfile:1.7"}
	if !reflect.DeepEqual(r.Inputs, want) {
		t.Errorf("inputs = %+v, want %+v", r.Inputs, want)
	}
}

func TestRunCustomFrontendNotice(t *testing.T) {
	tests := []struct {
		syntax string
		notice bool
	}{
		{"docker/dockerfile-upstream:master", true},
		{"docker/dockerfile:1.4-labs", true},
		{"example.com/frontend:1", true},
		{"docker/dockerfile:1", false},
		{"docker/dockerfile:1.4", false},
		{"docker/dockerfile:1.7.1", false},
		{"docker/dockerfile:1.7@sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", false},
		{"docker/dockerfile@sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", false},
		{"docker.io/docker/dockerfile:1", false},
		{"docker.io/docker/dockerfile@sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", false},
		{"docker/dockerfile@sha256:0123", true},
		{"docker/dockerfile", true},
	}
	for _, tt := range tests {
		r := run(t, newInput(t, "# syntax="+tt.syntax+"\nFROM scratch\n", fstest.MapFS{}))
		if !tt.notice {
			if len(r.Notices) != 0 {
				t.Errorf("%s: notices = %+v, want none", tt.syntax, r.Notices)
			}
			continue
		}
		want := report.Notice{
			Kind:     report.NoticeCustomFrontend,
			Message:  "syntax directive selects " + tt.syntax + "; parsing may differ from cacheblame's BuildKit v0.35.1 parser",
			Location: &report.Location{File: "Dockerfile", Line: 1, EndLine: 1},
		}
		if len(r.Notices) != 1 || r.Notices[0].Kind != want.Kind || r.Notices[0].Message != want.Message ||
			r.Notices[0].Location == nil || *r.Notices[0].Location != *want.Location {
			t.Errorf("%s: notices = %+v, want [%+v]", tt.syntax, r.Notices, want)
		}
	}
}

func TestRunParserWarningNotice(t *testing.T) {
	in := newInput(t, "FROM alpine\nRUN echo a \\\n\n    b\n", fstest.MapFS{})
	if len(in.Dockerfile.Warnings) != 1 {
		t.Fatalf("fixture has %d parser warnings, want 1", len(in.Dockerfile.Warnings))
	}
	w := in.Dockerfile.Warnings[0]
	r := run(t, in)
	if len(r.Notices) != 1 {
		t.Fatalf("notices = %+v, want one parser warning", r.Notices)
	}
	n := r.Notices[0]
	wantLoc := report.Location{File: "Dockerfile", Line: w.Location.StartLine, EndLine: w.Location.EndLine}
	if n.Kind != report.NoticeParserWarning || n.Message != w.Message || n.Location == nil || *n.Location != wantLoc {
		t.Errorf("notice = %+v (location %+v), want kind %q, message %q, location %+v",
			n, n.Location, report.NoticeParserWarning, w.Message, wantLoc)
	}
}

func TestRunUnreadableContext(t *testing.T) {
	in := newInput(t, "FROM scratch\nCOPY app /app\n", nil)
	in.ContextDir = "ctx"
	r := run(t, in)
	want := report.Notice{
		Kind:    report.NoticeContextUnreadable,
		Message: `build context "ctx" could not be read; CB010 skipped`,
	}
	if len(r.Notices) != 1 || r.Notices[0].Kind != want.Kind || r.Notices[0].Message != want.Message || r.Notices[0].Location != nil {
		t.Errorf("notices = %+v, want [%+v]", r.Notices, want)
	}
}

// spyRule records the Input it was given.
type spyRule struct{ got *Input }

func (s *spyRule) Code() string { return "CB999" }
func (s *spyRule) Check(in *Input) []report.Finding {
	cp := *in
	s.got = &cp
	return nil
}

// withRules replaces the registered rules for the duration of a test.
func withRules(t *testing.T, rs ...Rule) {
	t.Helper()
	saved := rules
	rules = rs
	t.Cleanup(func() { rules = saved })
}

func TestRunFillsCandidates(t *testing.T) {
	spy := &spyRule{}
	withRules(t, spy)
	run(t, newInput(t, "FROM scratch\n", fstest.MapFS{".git/HEAD": file("ref"), "main.go": file("package main")}))
	if spy.got == nil {
		t.Fatal("rule was not run")
	}
	if !spy.got.ContextReadable {
		t.Error("ContextReadable = false, want true")
	}
	want := []buildcontext.Candidate{{Path: ".git", Class: buildcontext.ClassVCS}}
	if len(spy.got.Candidates) != 1 || spy.got.Candidates[0] != want[0] {
		t.Errorf("Candidates = %+v, want %+v", spy.got.Candidates, want)
	}

	spy = &spyRule{}
	withRules(t, spy)
	run(t, newInput(t, "FROM scratch\n", nil))
	if spy.got == nil || spy.got.ContextReadable {
		t.Errorf("unreadable context: rule input = %+v, want ContextReadable false", spy.got)
	}
}

func TestRunHonoursCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	spy := &spyRule{}
	withRules(t, spy)
	r, err := Run(ctx, newInput(t, "FROM scratch\nCOPY . .\n", fstest.MapFS{}), Options{Tool: testTool})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if r != nil {
		t.Errorf("report = %+v, want nil", r)
	}
	if spy.got != nil {
		t.Error("rule ran after cancellation")
	}
}

func TestRulesRegistered(t *testing.T) {
	var got []string
	for _, r := range rules {
		got = append(got, r.Code())
	}
	if len(got) == 0 || got[0] != "CB501" {
		t.Errorf("rules = %q, want CB501 first", got)
	}
}
