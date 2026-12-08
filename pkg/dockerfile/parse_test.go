package dockerfile

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func parseFixture(t *testing.T, name string) *File {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse("Dockerfile", src)
	if err != nil {
		t.Fatalf("Parse(%s): %v", name, err)
	}
	return f
}

func kinds(ins []Instruction) []string {
	out := make([]string, 0, len(ins))
	for _, in := range ins {
		out = append(out, in.Kind)
	}
	return out
}

func TestParseStagesAndInstructions(t *testing.T) {
	f := parseFixture(t, "stages.Dockerfile")

	if f.Path != "Dockerfile" {
		t.Errorf("Path = %q", f.Path)
	}
	if f.Escape != '\\' {
		t.Errorf("Escape = %q, want backslash", f.Escape)
	}
	if f.Syntax != nil {
		t.Errorf("Syntax = %+v, want nil", f.Syntax)
	}
	if len(f.Lines) != 8 {
		t.Fatalf("len(Lines) = %d, want 8", len(f.Lines))
	}
	if len(f.Stages) != 2 {
		t.Fatalf("len(Stages) = %d, want 2", len(f.Stages))
	}

	s0, s1 := f.Stages[0], f.Stages[1]
	if s0.Index != 0 || s0.Name != "build" || s0.Base.Raw != "golang:1.27" || s0.Location != (Range{1, 1}) {
		t.Errorf("stage 0 = %+v", s0)
	}
	if got, want := kinds(s0.Instructions), []string{"WORKDIR", "COPY", "RUN"}; !reflect.DeepEqual(got, want) {
		t.Errorf("stage 0 kinds = %v, want %v", got, want)
	}
	wantLoc := []Range{{2, 2}, {3, 3}, {4, 4}}
	for i, in := range s0.Instructions {
		if in.Location != wantLoc[i] {
			t.Errorf("stage 0 instruction %d Location = %v, want %v", i, in.Location, wantLoc[i])
		}
	}
	if s0.Instructions[1].Copy == nil || s0.Instructions[2].Run == nil {
		t.Errorf("COPY/RUN payloads missing: %+v", s0.Instructions)
	}
	if s0.Instructions[1].Original != "COPY go.mod go.sum ./" {
		t.Errorf("Original = %q", s0.Instructions[1].Original)
	}

	if s1.Index != 1 || s1.Name != "" || s1.Base.Raw != "scratch" || s1.Location != (Range{6, 6}) {
		t.Errorf("stage 1 = %+v", s1)
	}
	if got, want := kinds(s1.Instructions), []string{"COPY", "ENTRYPOINT"}; !reflect.DeepEqual(got, want) {
		t.Errorf("stage 1 kinds = %v, want %v", got, want)
	}
	if s1.Instructions[0].Location != (Range{7, 7}) || s1.Instructions[1].Location != (Range{8, 8}) {
		t.Errorf("stage 1 locations = %v %v", s1.Instructions[0].Location, s1.Instructions[1].Location)
	}
}

func TestParseHeredocLocation(t *testing.T) {
	f := parseFixture(t, "heredoc.Dockerfile")
	ins := f.Stages[0].Instructions
	cp := ins[len(ins)-1]
	if cp.Kind != "COPY" {
		t.Fatalf("Kind = %q", cp.Kind)
	}
	if cp.Location != (Range{10, 12}) {
		t.Errorf("Location = %v, want {10 12}", cp.Location)
	}
	if cp.Copy == nil || !cp.Copy.Heredoc || cp.Copy.Dest != "/x" {
		t.Errorf("Copy = %+v", cp.Copy)
	}
}

func TestParseEscapeDirective(t *testing.T) {
	f := parseFixture(t, "escape.Dockerfile")
	if f.Escape != '`' {
		t.Errorf("Escape = %q, want backtick", f.Escape)
	}
	run := f.Stages[0].Instructions[0]
	if run.Kind != "RUN" || run.Location != (Range{3, 4}) {
		t.Errorf("RUN = %+v", run)
	}
}

func TestParseSyntaxDirective(t *testing.T) {
	f := parseFixture(t, "syntax.Dockerfile")
	if f.Syntax == nil {
		t.Fatal("Syntax = nil")
	}
	if f.Syntax.Value != "docker/dockerfile:1" || f.Syntax.Location != (Range{1, 1}) {
		t.Errorf("Syntax = %+v", *f.Syntax)
	}
}

func TestParseCopyFlags(t *testing.T) {
	f := parseFixture(t, "copyflags.Dockerfile")
	got := f.Stages[0].Instructions[0].Copy
	want := &Copy{
		Sources:  []string{"a", "b"},
		Dest:     "/dst/",
		From:     "build",
		Excludes: []string{".git/"},
		Parents:  true,
		Chown:    "app",
		Link:     true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Copy = %+v, want %+v", got, want)
	}
}

func TestParseAddIsAdd(t *testing.T) {
	f, err := Parse("Dockerfile", []byte("FROM alpine\nADD --chmod=644 src /dst\n"))
	if err != nil {
		t.Fatal(err)
	}
	in := f.Stages[0].Instructions[0]
	if in.Kind != "ADD" || in.Copy == nil || !in.Copy.IsAdd || in.Copy.Chmod != "644" ||
		!reflect.DeepEqual(in.Copy.Sources, []string{"src"}) || in.Copy.Dest != "/dst" {
		t.Errorf("ADD = %+v / %+v", in, in.Copy)
	}
}

func TestParseArgs(t *testing.T) {
	f := parseFixture(t, "args.Dockerfile")
	if len(f.MetaArgs) != 2 {
		t.Fatalf("MetaArgs = %v", f.MetaArgs)
	}
	a, b := f.MetaArgs[0], f.MetaArgs[1]
	if a.Name != "A" || a.HasDefault || b.Name != "B" || !b.HasDefault {
		t.Errorf("MetaArgs = [{%s %v} {%s %v}]", a.Name, a.HasDefault, b.Name, b.HasDefault)
	}
	if a.Location != (Range{1, 1}) || b.Location != (Range{1, 1}) {
		t.Errorf("locations = %v %v", a.Location, b.Location)
	}
	if b.value != "1" {
		t.Errorf("default not kept for later resolution: %q", b.value)
	}
	for _, s := range []string{
		fmt.Sprintf("%+v %#v", f.MetaArgs, f.MetaArgs),
		fmt.Sprintf("%v %+v %#v", f.MetaArgs[1], f.MetaArgs[1], f.MetaArgs[1]),
		fmt.Sprintf("%v %+v %#v", &f.MetaArgs[1], &f.MetaArgs[1], &f.MetaArgs[1]),
	} {
		if strings.Contains(s, "=1") || strings.Contains(s, `"1"`) {
			t.Errorf("formatted args reveal default: %s", s)
		}
	}
}

func TestParseArgInStage(t *testing.T) {
	f, err := Parse("Dockerfile", []byte("FROM alpine\nARG GIT_COMMIT=deadbeef\n"))
	if err != nil {
		t.Fatal(err)
	}
	in := f.Stages[0].Instructions[0]
	if in.Kind != "ARG" || len(in.Args) != 1 || in.Args[0].Name != "GIT_COMMIT" || !in.Args[0].HasDefault {
		t.Errorf("ARG = %+v", in)
	}
	if len(f.MetaArgs) != 0 {
		t.Errorf("MetaArgs = %v, want none", f.MetaArgs)
	}
}

func TestParseRunForms(t *testing.T) {
	f := parseFixture(t, "run.Dockerfile")
	ins := f.Stages[0].Instructions
	if len(ins) != 3 {
		t.Fatalf("instructions = %v", kinds(ins))
	}
	if ins[0].Run == nil || ins[0].Run.Command != "echo hi" {
		t.Errorf("shell form = %+v", ins[0].Run)
	}
	if ins[1].Run == nil || ins[1].Run.Command != "npm ci" {
		t.Errorf("exec form = %+v", ins[1].Run)
	}
	if ins[2].Run == nil || len(ins[2].Run.Heredocs) != 1 || ins[2].Run.Heredocs[0] != "set -e\necho body\n" {
		t.Errorf("heredoc form = %+v", ins[2].Run)
	}
	if ins[2].Location != (Range{4, 7}) {
		t.Errorf("heredoc Location = %v", ins[2].Location)
	}
}

func asParseError(t *testing.T, err error) *ParseError {
	t.Helper()
	if err == nil {
		t.Fatal("err = nil, want *ParseError")
	}
	var pe *ParseError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %T (%v), want *ParseError", err, err)
	}
	return pe
}

func TestParseErrorHasLine(t *testing.T) {
	_, err := Parse("Dockerfile", []byte("FROM alpine\nCOPY onlyone\n"))
	pe := asParseError(t, err)
	if pe.Line != 2 || pe.Path != "Dockerfile" {
		t.Errorf("ParseError = %+v", pe)
	}
	if !strings.HasPrefix(pe.Error(), "Dockerfile:2: ") {
		t.Errorf("Error() = %q", pe.Error())
	}
}

func TestParseErrorInstructionBeforeFrom(t *testing.T) {
	_, err := Parse("Dockerfile", []byte("ARG A\nRUN true\nFROM alpine\n"))
	if pe := asParseError(t, err); pe.Line != 2 {
		t.Errorf("Line = %d, want 2", pe.Line)
	}
}

func TestParseEmptyFile(t *testing.T) {
	_, err := Parse("Dockerfile", []byte(""))
	if pe := asParseError(t, err); pe.Line != 1 {
		t.Errorf("Line = %d, want 1", pe.Line)
	}
}

func TestParseErrorsNeverRevealValues(t *testing.T) {
	for _, src := range []string{
		"FROM alpine\nENV TOKEN=s3cr3tvalue s3cr3tvalue\n",
		"FROM alpine\nENV TOKEN s3cr3tvalue\nENV A=b s3cr3tvalue\n",
	} {
		_, err := Parse("Dockerfile", []byte(src))
		if err == nil {
			continue
		}
		pe := asParseError(t, err)
		if strings.Contains(pe.Error(), "s3cr3tvalue") {
			t.Errorf("error reveals a value: %q", pe.Error())
		}
	}
}

func TestParseCRLF(t *testing.T) {
	lf, err := os.ReadFile(filepath.Join("testdata", "stages.Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	crlf := bytes.ReplaceAll(lf, []byte("\n"), []byte("\r\n"))
	want, err := Parse("Dockerfile", lf)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse("Dockerfile", crlf)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CRLF parse differs from LF parse:\n got %+v\nwant %+v", got, want)
	}
	for i, l := range got.Lines {
		if strings.Contains(l, "\r") {
			t.Errorf("line %d contains \\r: %q", i+1, l)
		}
	}
}

func TestParseWarnings(t *testing.T) {
	f := parseFixture(t, "warning.Dockerfile")
	if len(f.Warnings) != 1 {
		t.Fatalf("Warnings = %+v, want 1", f.Warnings)
	}
	w := f.Warnings[0]
	if w.Message == "" || w.Location.StartLine == 0 || w.Location.EndLine < w.Location.StartLine {
		t.Errorf("Warning = %+v", w)
	}
}

func TestParseWarningsNeverRevealValues(t *testing.T) {
	f, err := Parse("Dockerfile", []byte("FROM alpine\nENV A=s3cr3tvalue \\\n\n    B=c\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Warnings) != 1 {
		t.Fatalf("Warnings = %+v, want 1", f.Warnings)
	}
	if strings.Contains(f.Warnings[0].Message, "s3cr3tvalue") {
		t.Errorf("warning reveals a value: %q", f.Warnings[0].Message)
	}
}

func TestExportedAPIHasNoBuildKitTypes(t *testing.T) {
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type, string)
	walk = func(typ reflect.Type, path string) {
		if seen[typ] {
			return
		}
		seen[typ] = true
		if strings.HasPrefix(typ.PkgPath(), "github.com/moby/") {
			t.Errorf("%s has BuildKit type %s", path, typ)
		}
		switch typ.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array:
			walk(typ.Elem(), path+"[]")
		case reflect.Map:
			walk(typ.Key(), path+"{key}")
			walk(typ.Elem(), path+"{}")
		case reflect.Struct:
			for i := range typ.NumField() {
				fld := typ.Field(i)
				walk(fld.Type, path+"."+fld.Name)
			}
		}
	}
	walk(reflect.TypeFor[File](), "File")
	walk(reflect.TypeFor[ParseError](), "ParseError")
}
