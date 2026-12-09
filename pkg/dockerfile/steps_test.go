package dockerfile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func planFixture(t *testing.T, name string, opt BuildOptions) *Plan {
	t.Helper()
	p, err := parseFixture(t, name).Plan(opt)
	if err != nil {
		t.Fatalf("Plan(%s): %v", name, err)
	}
	return p
}

func planSource(t *testing.T, src string, opt BuildOptions) *Plan {
	t.Helper()
	f, err := Parse("Dockerfile", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.Plan(opt)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	return p
}

func stepLines(p *Plan) []int {
	out := make([]int, 0, len(p.Steps))
	for _, s := range p.Steps {
		out = append(out, s.Location.StartLine)
	}
	return out
}

// TestPlanNumbering uses the example of design §6: every instruction of the
// built stages counts, FROM included, the global ARG before the first FROM
// does not.
func TestPlanNumbering(t *testing.T) {
	p := planFixture(t, "steps-example.Dockerfile", BuildOptions{})

	if got, want := stepLines(p), []int{2, 3, 4, 5, 6, 7, 9, 10, 11}; !reflect.DeepEqual(got, want) {
		t.Fatalf("step lines = %v, want %v", got, want)
	}
	if p.Of != 9 {
		t.Errorf("Of = %d, want 9", p.Of)
	}
	if !reflect.DeepEqual(p.Stages, []int{0, 1}) {
		t.Errorf("Stages = %v, want [0 1]", p.Stages)
	}
	for i, s := range p.Steps {
		if s.Number != i+1 {
			t.Errorf("step %d Number = %d", i, s.Number)
		}
	}
	type want struct {
		stage     int
		name      string
		stageStep int
		from      bool
	}
	wants := []want{
		{0, "build", 1, true}, {0, "build", 2, false}, {0, "build", 3, false}, {0, "build", 4, false},
		{0, "build", 5, false}, {0, "build", 6, false},
		{1, "runtime", 1, true}, {1, "runtime", 2, false}, {1, "runtime", 3, false},
	}
	for i, w := range wants {
		s := p.Steps[i]
		if s.StageIndex != w.stage || s.StageName != w.name || s.StageStep != w.stageStep || (s.Instr == nil) != w.from {
			t.Errorf("step %d = stage %d %q stageStep %d from %v, want %+v",
				s.Number, s.StageIndex, s.StageName, s.StageStep, s.Instr == nil, w)
		}
	}
	if k := p.Steps[7].Instr.Kind; k != "COPY" {
		t.Errorf("step 8 kind = %q, want COPY", k)
	}
}

func TestPlanUnnamedStageNames(t *testing.T) {
	p := planFixture(t, "steps-nosyntax.Dockerfile", BuildOptions{})
	if got := p.Steps[0].StageName; got != "stage-0" {
		t.Errorf("StageName = %q, want stage-0", got)
	}
	if got := p.Steps[len(p.Steps)-1].StageName; got != "stage-1" {
		t.Errorf("StageName = %q, want stage-1", got)
	}
}

func TestPlanTargetPrunesStages(t *testing.T) {
	p := planFixture(t, "steps-mstage.Dockerfile", BuildOptions{Target: "deps"})
	if !reflect.DeepEqual(p.Stages, []int{1}) {
		t.Errorf("Stages = %v, want [1]", p.Stages)
	}
	if got, want := stepLines(p), []int{6, 7, 8, 9}; !reflect.DeepEqual(got, want) {
		t.Errorf("step lines = %v, want %v", got, want)
	}
	if p.Of != 4 {
		t.Errorf("Of = %d, want 4", p.Of)
	}

	// The last stage depends on base (FROM base) and deps (COPY --from=deps).
	p = planFixture(t, "steps-mstage.Dockerfile", BuildOptions{})
	if !reflect.DeepEqual(p.Stages, []int{0, 1, 2}) {
		t.Errorf("Stages = %v, want [0 1 2]", p.Stages)
	}
	if got, want := stepLines(p), []int{1, 2, 3, 4, 6, 7, 8, 9, 11, 12, 13, 14, 15}; !reflect.DeepEqual(got, want) {
		t.Errorf("step lines = %v, want %v", got, want)
	}

	// --target is case-insensitive, as stage names are.
	p = planFixture(t, "steps-mstage.Dockerfile", BuildOptions{Target: "BASE"})
	if !reflect.DeepEqual(p.Stages, []int{0}) {
		t.Errorf("Stages = %v, want [0]", p.Stages)
	}
}

func TestPlanUnknownTarget(t *testing.T) {
	f := parseFixture(t, "steps-mstage.Dockerfile")
	if _, err := f.Plan(BuildOptions{Target: "nope"}); err == nil {
		t.Fatal("Plan with an unknown target: want error")
	}
}

func TestPlanRunMountFromIsDependency(t *testing.T) {
	src := "FROM alpine AS tools\nRUN echo x > /x\n\nFROM alpine AS unused\nRUN true\n\n" +
		"FROM alpine\nRUN --mount=type=bind,from=tools,target=/t cat /t/x\n"
	p := planSource(t, src, BuildOptions{})
	if !reflect.DeepEqual(p.Stages, []int{0, 2}) {
		t.Errorf("Stages = %v, want [0 2]", p.Stages)
	}
}

func TestPlanCopyFromIndexIsDependency(t *testing.T) {
	p := planFixture(t, "steps-nosyntax.Dockerfile", BuildOptions{})
	if !reflect.DeepEqual(p.Stages, []int{0, 1}) {
		t.Errorf("Stages = %v, want [0 1]", p.Stages)
	}
}

func TestBuildKitOrdinalsSkipArgEnv(t *testing.T) {
	p := planSource(t, "FROM alpine\nARG A=1\nENV B=2\nRUN echo hi\n", BuildOptions{})
	if p.Of != 4 {
		t.Fatalf("Of = %d, want 4", p.Of)
	}
	got := [][2]int{}
	for _, s := range p.Steps {
		got = append(got, [2]int{s.BuildKitOrdinal, s.BuildKitTotal})
	}
	want := [][2]int{{1, 2}, {0, 2}, {0, 2}, {2, 2}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("BuildKit ordinals = %v, want %v", got, want)
	}
	if !p.Steps[3].MatchesVertexName("[2/2] RUN echo hi") {
		t.Error("RUN does not match [2/2]")
	}
}

func TestBuildKitOrdinalsSkipFromStageAndScratch(t *testing.T) {
	src := "FROM alpine AS a\nRUN true\nFROM a\nLABEL x=y\nCOPY f /\nFROM scratch\nCOPY --from=1 /f /\n"
	p := planSource(t, src, BuildOptions{})
	got := [][2]int{}
	for _, s := range p.Steps {
		got = append(got, [2]int{s.BuildKitOrdinal, s.BuildKitTotal})
	}
	want := [][2]int{{1, 2}, {2, 2}, {0, 1}, {0, 1}, {1, 1}, {0, 1}, {1, 1}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("BuildKit ordinals = %v, want %v", got, want)
	}
}

func TestMatchesVertexNamePaddingAndPlatform(t *testing.T) {
	var b strings.Builder
	b.WriteString("FROM alpine AS app\n")
	for i := range 10 {
		fmt.Fprintf(&b, "RUN echo %d\n", i)
	}
	p := planSource(t, b.String(), BuildOptions{})
	s := p.Steps[1]
	for _, name := range []string{
		"[app  2/11] RUN echo 0",
		"[ 2/11] RUN echo 0", // single-stage builds drop the stage name
		"[linux/amd64 app  2/11] RUN echo 0",
	} {
		if !s.MatchesVertexName(name) {
			t.Errorf("step 2 does not match %q", name)
		}
	}
	for _, name := range []string{
		"[app  3/11] RUN echo 0",
		"[app  2/10] RUN echo 0",
		"[other  2/11] RUN echo 0",
		"[app  2/11] RUN echo 1",
		"[internal] load build context",
		"RUN echo 0",
	} {
		if s.MatchesVertexName(name) {
			t.Errorf("step 2 matches %q", name)
		}
	}
}

// vertexNameCase is a list of step vertex names recorded from real builds
// (docker buildx v0.39.0; BuildKit v0.34.2 docker driver, v0.35.1 and v0.27.0
// docker-container), with the options of the build. Only step names ("[...]")
// are kept; the only build-arg value is the synthetic "synthetic-1".
type vertexNameCase struct {
	Dockerfile    string            `json:"dockerfile"`
	Target        string            `json:"target"`
	Platform      string            `json:"platform"`
	BuildArgs     map[string]string `json:"buildArgs"`
	NamedContexts []string          `json:"namedContexts"`
	Names         []string          `json:"names"`
}

func TestBuildKitOrdinalsMatchFixtures(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "vertexnames", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no vertex name fixtures: %v", err)
	}
	for _, file := range files {
		t.Run(strings.TrimSuffix(filepath.Base(file), ".json"), func(t *testing.T) {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var c vertexNameCase
			if err := json.Unmarshal(raw, &c); err != nil {
				t.Fatal(err)
			}
			p := planFixture(t, c.Dockerfile, BuildOptions{
				Target: c.Target, Platform: c.Platform, BuildArgs: c.BuildArgs, NamedContexts: c.NamedContexts,
			})
			matched := map[int]bool{}
			for _, name := range c.Names {
				var hits []Step
				for _, s := range p.Steps {
					if s.MatchesVertexName(name) {
						hits = append(hits, s)
					}
				}
				switch {
				case len(hits) == 0:
					t.Errorf("no step matches vertex %q", name)
				case len(hits) > 1 && !allFrom(hits):
					t.Errorf("vertex %q matches %d steps", name, len(hits))
				}
				for _, s := range hits {
					if matched[s.Number] {
						t.Errorf("step %d matches more than one vertex", s.Number)
					}
					matched[s.Number] = true
				}
			}
		})
	}
}

func allFrom(steps []Step) bool {
	for _, s := range steps {
		if s.Instr != nil {
			return false
		}
	}
	return true
}

func TestSharedFromMatchesEveryStage(t *testing.T) {
	p := planFixture(t, "steps-mstage.Dockerfile", BuildOptions{})
	name := "[deps 1/4] FROM docker.io/library/busybox:1.37@sha256:" + strings.Repeat("0", 64)
	var lines []int
	for _, s := range p.Steps {
		if s.MatchesVertexName(name) {
			lines = append(lines, s.Location.StartLine)
		}
	}
	if !reflect.DeepEqual(lines, []int{1, 6}) {
		t.Errorf("shared FROM matches steps at lines %v, want [1 6]", lines)
	}
}

func TestNamedContextShiftsOrdinals(t *testing.T) {
	p := planFixture(t, "steps-mstage.Dockerfile", BuildOptions{NamedContexts: []string{"docker.io/library/busybox:1.37"}})
	s := p.Steps[1] // WORKDIR /app
	if s.BuildKitOrdinal != 1 || s.BuildKitTotal != 4 {
		t.Errorf("WORKDIR ordinal = %d/%d, want 1/4", s.BuildKitOrdinal, s.BuildKitTotal)
	}
	if p.Steps[0].BuildKitOrdinal != 0 {
		t.Errorf("FROM replaced by a named context has ordinal %d, want 0", p.Steps[0].BuildKitOrdinal)
	}
}

func TestNamedContextReplacesStage(t *testing.T) {
	p := planFixture(t, "steps-mstage.Dockerfile", BuildOptions{NamedContexts: []string{"deps"}})
	if !reflect.DeepEqual(p.Stages, []int{0, 2}) {
		t.Errorf("Stages = %v, want [0 2]", p.Stages)
	}
}

func TestExpandUsesBuildArgsOverDefaults(t *testing.T) {
	src := "FROM alpine\nARG V=synthetic-default\nRUN echo $V\n"
	p := planSource(t, src, BuildOptions{BuildArgs: map[string]string{"V": "synthetic-1"}})
	got := p.Steps[2].Expanded.text
	if !strings.Contains(got, "synthetic-1") || strings.Contains(got, "synthetic-default") {
		t.Errorf("expanded RUN = %q, want the build-arg value", got)
	}
	if !p.Steps[2].MatchesVertexName("[2/2] RUN echo synthetic-1") {
		t.Error("RUN does not match its vertex name")
	}

	p = planSource(t, src, BuildOptions{})
	if got := p.Steps[2].Expanded.text; !strings.Contains(got, "synthetic-default") {
		t.Errorf("expanded RUN without build args = %q, want the default", got)
	}
}

func TestExpandRunKeepsQuotesAndUnsetVariables(t *testing.T) {
	src := "FROM alpine\nARG V\nRUN echo \"$V\" $UNSET 'a b'\nWORKDIR \"/w/$UNSET\"\n"
	p := planSource(t, src, BuildOptions{BuildArgs: map[string]string{"V": "synthetic-1"}})
	if got, want := p.Steps[2].Expanded.text, `RUN echo "synthetic-1" $UNSET 'a b'`; got != want {
		t.Errorf("RUN = %q, want %q", got, want)
	}
	if got, want := p.Steps[3].Expanded.text, "WORKDIR /w/"; got != want {
		t.Errorf("WORKDIR = %q, want %q", got, want)
	}
}

func TestExpandHeredocSummary(t *testing.T) {
	p := planFixture(t, "steps-nosyntax.Dockerfile", BuildOptions{BuildArgs: map[string]string{"CB_ARG": "synthetic-1"}})
	var heredoc Step
	for _, s := range p.Steps {
		if s.Location.StartLine == 12 {
			heredoc = s
		}
	}
	if got, want := heredoc.Expanded.text, "RUN <<EOT (echo heredoc synthetic-1 > /tmp/h)"; got != want {
		t.Errorf("heredoc RUN = %q, want %q", got, want)
	}
}

func TestStepFormatHidesExpansion(t *testing.T) {
	src := "FROM alpine AS a\nARG V=synthetic-default\nARG W\nENV E=$W\nRUN echo $V $W $E\n"
	f, err := Parse("Dockerfile", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	opt := BuildOptions{BuildArgs: map[string]string{"W": "synthetic-1"}}
	p, err := f.Plan(opt)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Steps[4].Expanded.text, "synthetic-1") {
		t.Fatalf("test setup: expansion lacks the value: %q", p.Steps[4].Expanded.text)
	}
	env := f.StageEnv(0, nil, opt)
	values := []any{p, *p, p.Steps, p.Steps[4], &p.Steps[4], p.Steps[4].Expanded, env, opt}
	for _, v := range values {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
			out := fmt.Sprintf(verb, v)
			for _, secret := range []string{"synthetic-1", "synthetic-default"} {
				if strings.Contains(out, secret) {
					t.Errorf("%s of %T reveals %q: %s", verb, v, secret, out)
				}
			}
		}
	}
}
