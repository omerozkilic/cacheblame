package analyze

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/fingerprint"
	"github.com/omerozkilic/cacheblame/pkg/report"
	"github.com/omerozkilic/cacheblame/pkg/store"
	"github.com/omerozkilic/cacheblame/pkg/trace"
)

// icBuild is one side of an input-cause test: a Dockerfile and the build
// options it was built with.
type icBuild struct {
	dockerfile string
	opt        dockerfile.BuildOptions
}

// icFingerprint plans and fingerprints b with the shared test key; the
// context is not fingerprinted.
func icFingerprint(t *testing.T, b icBuild, id string) (*dockerfile.File, *dockerfile.Plan, *fingerprint.Fingerprint) {
	t.Helper()
	f, err := dockerfile.Parse("Dockerfile", []byte(b.dockerfile))
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.Plan(b.opt)
	if err != nil {
		t.Fatal(err)
	}
	k, err := fingerprint.NewKeyer(bytes.Repeat([]byte{3}, fingerprint.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	fp, err := fingerprint.Build(fingerprint.BuildInput{
		File: f, Plan: p, Options: b.opt, DockerfileBytes: []byte(b.dockerfile),
		Keyer: k, ID: id, Tool: "v0.2.0",
		Build: fingerprint.BuildMeta{Outcome: "succeeded", Builder: report.Builder{Name: "default", Node: "default"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return f, p, fp
}

// icInput is the analysis of cur against the baseline base, both on the same
// builder, with the trace given by specs (mapped by provenance) and the miss
// roots given.
func icInput(t *testing.T, base, cur icBuild, specs []vspec, roots ...int) Input {
	t.Helper()
	_, _, bfp := icFingerprint(t, base, "base")
	f, p, cfp := icFingerprint(t, cur, "cur")
	tr, m := fakeTrace(specs)
	var rs []trace.Root
	for _, r := range roots {
		rs = append(rs, trace.Root{Step: r, Digest: vdigest(r)})
	}
	var args []string
	for name := range cur.opt.BuildArgs {
		args = append(args, name)
	}
	return Input{
		Command:  "build",
		Tool:     report.Tool{Name: "cacheblame", Version: "v0.2.0"},
		Inputs:   report.Inputs{Context: ".", Dockerfile: "Dockerfile", BuildArgs: args},
		Build:    report.Build{Builder: report.Builder{Name: "default", Node: "default"}},
		Current:  cfp,
		Baseline: store.Selection{Baseline: bfp, TiedBy: report.TiedBySameBuilder},
		Trace:    tr, Mapping: m, Roots: rs, Plan: p, File: f,
	}
}

// chain returns specs for steps that each read the previous one: the first
// is cached, the others missed.
func chain(steps ...int) []vspec {
	var out []vspec
	for i, s := range steps {
		v := vspec{step: s, cached: i == 0, startMs: int64(i) * 10, durMs: 10}
		if i > 0 {
			v.inputs = []int{steps[i-1]}
		}
		out = append(out, v)
	}
	return out
}

// causesOf returns the causes of code in r.
func causesOf(r *report.Report, code string) []report.Cause {
	var out []report.Cause
	for _, c := range r.Causes {
		if c.Code == code {
			out = append(out, c)
		}
	}
	return out
}

// oneCause returns the only cause of code in r.
func oneCause(t *testing.T, r *report.Report, code string) report.Cause {
	t.Helper()
	cs := causesOf(r, code)
	if len(cs) != 1 {
		t.Fatalf("%s causes = %+v, want exactly one (all causes: %+v)", code, cs, r.Causes)
	}
	return cs[0]
}

func evidenceOf(t *testing.T, c report.Cause) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(c.Evidence, &m); err != nil {
		t.Fatalf("evidence %s: %v", c.Evidence, err)
	}
	return m
}

func wantEvidence(t *testing.T, c report.Cause, want string) {
	t.Helper()
	var w map[string]any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if got := evidenceOf(t, c); !reflect.DeepEqual(got, w) {
		t.Errorf("evidence = %s, want %s", c.Evidence, want)
	}
}

func loc(line int, role string) report.Location {
	return report.Location{File: "Dockerfile", Line: line, EndLine: line, Role: role}
}

func TestCB100TextChange(t *testing.T) {
	base := icBuild{dockerfile: "FROM alpine\nRUN echo one\nRUN echo two\n"}
	cur := icBuild{dockerfile: "FROM alpine\nRUN echo ONE\nRUN echo two\n"}
	r := run(t, icInput(t, base, cur, chain(1, 2, 3), 2))

	c := oneCause(t, r, "CB100")
	if c.Step != 2 || c.Location != loc(2, "") || len(c.Related) != 0 {
		t.Errorf("cause = step %d at %+v related %+v, want step 2 at line 2 without related", c.Step, c.Location, c.Related)
	}
	if c.Confidence != report.ConfidenceLikely || c.Severity != report.SeverityNote {
		t.Errorf("confidence %s severity %s, want likely note", c.Confidence, c.Severity)
	}
	wantEvidence(t, c, `{"instruction":"RUN","change":"text","before":"RUN echo one","after":"RUN echo ONE"}`)
	if c.Summary != "RUN on line 2 missed because the instruction changed since the baseline" {
		t.Errorf("summary = %q", c.Summary)
	}
	if len(r.Causes) != 1 {
		t.Errorf("causes = %+v, want the CB100 only", r.Causes)
	}
}

func TestCB100EnvValueAboveRun(t *testing.T) {
	base := icBuild{dockerfile: "FROM alpine\nENV MODE=valueone-cb\nRUN make\n"}
	cur := icBuild{dockerfile: "FROM alpine\nENV MODE=valuetwo-cb\nRUN make\n"}
	r := run(t, icInput(t, base, cur, chain(1, 3), 3))

	c := oneCause(t, r, "CB100")
	if c.Step != 3 || c.Location != loc(2, "") {
		t.Errorf("cause = step %d at %+v, want step 3 at line 2", c.Step, c.Location)
	}
	if !reflect.DeepEqual(c.Related, []report.Location{loc(3, "invalidated-step")}) {
		t.Errorf("related = %+v, want line 3 invalidated-step", c.Related)
	}
	ev := evidenceOf(t, c)
	if ev["instruction"] != "ENV" || ev["change"] != "value" || !reflect.DeepEqual(ev["keys"], []any{"MODE"}) {
		t.Errorf("evidence = %s, want ENV value change of MODE", c.Evidence)
	}
	b, _ := json.Marshal(r)
	if bytes.Contains(b, []byte("valueone")) || bytes.Contains(b, []byte("valuetwo")) {
		t.Errorf("report contains an ENV value: %s", b)
	}
	if !strings.Contains(c.Summary, "MODE") || !strings.Contains(c.Summary, "line 2") {
		t.Errorf("summary = %q, want the key and the ENV line", c.Summary)
	}
}

func TestCB100InsertedRemoved(t *testing.T) {
	t.Run("inserted", func(t *testing.T) {
		base := icBuild{dockerfile: "FROM alpine\nRUN echo two\n"}
		cur := icBuild{dockerfile: "FROM alpine\nRUN echo one\nRUN echo two\n"}
		r := run(t, icInput(t, base, cur, chain(1, 2, 3), 2))
		c := oneCause(t, r, "CB100")
		if c.Step != 2 || c.Location != loc(2, "") {
			t.Errorf("cause = step %d at %+v", c.Step, c.Location)
		}
		wantEvidence(t, c, `{"instruction":"RUN","change":"inserted","after":"RUN echo one"}`)
	})
	t.Run("removed", func(t *testing.T) {
		base := icBuild{dockerfile: "FROM alpine\nWORKDIR /src\nRUN echo two\n"}
		cur := icBuild{dockerfile: "FROM alpine\nRUN echo two\n"}
		r := run(t, icInput(t, base, cur, chain(1, 2), 2))
		c := oneCause(t, r, "CB100")
		if c.Step != 2 || c.Location != loc(2, "") {
			t.Errorf("cause = step %d at %+v", c.Step, c.Location)
		}
		wantEvidence(t, c, `{"instruction":"WORKDIR","change":"removed","before":"WORKDIR /src"}`)
	})
}

func TestCB100ChmodFlag(t *testing.T) {
	base := icBuild{dockerfile: "FROM alpine\nCOPY --chmod=644 run.sh /run.sh\n"}
	cur := icBuild{dockerfile: "FROM alpine\nCOPY --chmod=755 run.sh /run.sh\n"}
	r := run(t, icInput(t, base, cur, chain(1, 2), 2))
	c := oneCause(t, r, "CB100")
	wantEvidence(t, c, `{"instruction":"COPY","change":"text","before":"COPY --chmod=644 run.sh /run.sh","after":"COPY --chmod=755 run.sh /run.sh"}`)
}

func TestCB100WhitespaceIsNotAChange(t *testing.T) {
	base := icBuild{dockerfile: "FROM alpine\nRUN apk add \\\n    git\n"}
	cur := icBuild{dockerfile: "FROM alpine\n\n# install git\nRUN apk add \\\n    git\n"}
	in := icInput(t, base, cur, chain(1, 2), 2)
	if d := DiffSteps(in.Current, in.Baseline.Baseline)[2]; d.Instruction.Changed {
		t.Fatalf("diff = %+v, want no instruction change", d.Instruction)
	}
	if got := (instructionRule{}).Explain(&ruleCtx{in: &in}, in.Roots[0], DiffSteps(in.Current, in.Baseline.Baseline)[2]); len(got) != 0 {
		t.Errorf("CB100 causes = %+v, want none", got)
	}
	r := run(t, in)
	if len(causesOf(r, "CB100")) != 0 {
		t.Errorf("causes = %+v, want no CB100", r.Causes)
	}
}
