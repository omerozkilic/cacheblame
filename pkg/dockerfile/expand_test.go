package dockerfile

import (
	"reflect"
	"testing"
)

func stageEnvOf(t *testing.T, src string, stage, instr int, opt BuildOptions) Env {
	t.Helper()
	f, err := Parse("Dockerfile", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var upTo *Instruction
	if instr >= 0 {
		upTo = &f.Stages[stage].Instructions[instr]
	}
	return f.StageEnv(stage, upTo, opt)
}

func expandOK(t *testing.T, e Env, word string) string {
	t.Helper()
	out, err := e.Expand(word)
	if err != nil {
		t.Fatalf("Expand(%q): %v", word, err)
	}
	return out
}

func TestStageEnvScoping(t *testing.T) {
	src := `ARG META=meta-default
ARG OTHER=other
FROM alpine AS a
ARG META
ARG LOCAL=local
ENV LOCAL=from-env
COPY $META/$OTHER/$LOCAL /dst
FROM a
COPY $META/$LOCAL /dst
`
	// A meta ARG is visible in a stage only after it is declared again there.
	e := stageEnvOf(t, src, 0, 0, BuildOptions{})
	if got := expandOK(t, e, "[$META]"); got != "[]" {
		t.Errorf("before ARG META: %q, want []", got)
	}
	if got := e.Keys(); len(got) != 0 {
		t.Errorf("Keys before ARG META = %v, want none", got)
	}

	// Up to COPY: META re-declared, OTHER not, ENV overrides the ARG LOCAL.
	e = stageEnvOf(t, src, 0, 3, BuildOptions{})
	if got, want := expandOK(t, e, "$META/$OTHER/$LOCAL"), "meta-default//from-env"; got != want {
		t.Errorf("at COPY: %q, want %q", got, want)
	}
	if got, want := e.Keys(), []string{"LOCAL", "META"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Keys = %v, want %v", got, want)
	}

	// Build args override the meta default; a stage FROM another stage
	// inherits its ARG and ENV values.
	opt := BuildOptions{BuildArgs: map[string]string{"META": "cli", "LOCAL": "cli-local"}}
	e = stageEnvOf(t, src, 1, -1, opt)
	if got, want := expandOK(t, e, "$META/$LOCAL"), "cli/from-env"; got != want {
		t.Errorf("stage 1: %q, want %q", got, want)
	}
}

func TestStageEnvArgDefaultsExpand(t *testing.T) {
	src := "FROM alpine\nENV BASE=/opt\nARG DIR=${BASE}/app\nARG NOVALUE\nWORKDIR $DIR\n"
	e := stageEnvOf(t, src, 0, 2, BuildOptions{})
	if got := expandOK(t, e, "$DIR"); got != "/opt/app" {
		t.Errorf("$DIR = %q, want /opt/app", got)
	}
	if got, want := e.Keys(), []string{"BASE", "DIR"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Keys = %v, want %v (an ARG without a value sets nothing)", got, want)
	}
}

func TestStageEnvPlatformArgs(t *testing.T) {
	src := "FROM alpine\nARG TARGETARCH\nARG TARGETOS\nRUN true\n"
	e := stageEnvOf(t, src, 0, 2, BuildOptions{Platform: "linux/arm64/v8"})
	if got := expandOK(t, e, "$TARGETOS-$TARGETARCH"); got != "linux-arm64" {
		t.Errorf("platform args = %q, want linux-arm64", got)
	}
}

func TestStageEnvEscapeDirective(t *testing.T) {
	src := "# escape=`\nFROM alpine\nENV A=x`$y B=\"a b\"\nRUN true\n"
	e := stageEnvOf(t, src, 0, 1, BuildOptions{})
	if got := expandOK(t, e, "$A|$B"); got != "x$y|a b" {
		t.Errorf("ENV with escape ` = %q, want %q", got, "x$y|a b")
	}
}

func TestStageEnvLegacyEnvForm(t *testing.T) {
	src := "FROM alpine\nENV NAME some value\nRUN true\n"
	e := stageEnvOf(t, src, 0, 1, BuildOptions{})
	if got := expandOK(t, e, "$NAME"); got != "some value" {
		t.Errorf("legacy ENV = %q, want %q", got, "some value")
	}
}
