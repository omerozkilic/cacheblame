package analyze

import (
	"crypto/sha256"
	"reflect"
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/fingerprint"
)

// fp returns a comparable fingerprint with the given stages.
func fp(stages ...fingerprint.Stage) *fingerprint.Fingerprint {
	return &fingerprint.Fingerprint{
		Kind:          fingerprint.Kind,
		SchemaVersion: fingerprint.SchemaVersion,
		DigestKey:     fingerprint.DigestKey{Alg: fingerprint.DigestAlg, ID: "k1:0000000000000001"},
		Algorithms: fingerprint.Algorithms{
			File:        fingerprint.AlgFile,
			Instruction: fingerprint.AlgInstruction,
			Value:       fingerprint.AlgValue,
		},
		Stages: stages,
	}
}

func stage(index int, name string, steps ...fingerprint.Step) fingerprint.Stage {
	for i := range steps {
		steps[i].StageStep = i
	}
	return fingerprint.Stage{Index: index, Name: name, Steps: steps}
}

// step returns a step whose instruction digest is derived from text, so equal
// texts have equal digests.
func step(n, line int, keyword, text string) fingerprint.Step {
	return fingerprint.Step{
		Step:        n,
		Keyword:     keyword,
		Location:    fingerprint.Location{Line: line, EndLine: line},
		Instruction: fingerprint.Instruction{Digest: "hmac:" + text, Display: text},
	}
}

func withValues(s fingerprint.Step, kv ...string) fingerprint.Step {
	s.Values = map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		s.Values[kv[i]] = kv[i+1]
	}
	return s
}

func unchanged(t *testing.T, d StepDiff) {
	t.Helper()
	if !d.Comparable || d.Instruction.Changed || d.Selection != nil || len(d.Args) != 0 || d.BaseImage || d.NamedContext {
		t.Errorf("step %d: diff = %+v, want comparable and unchanged", d.Step, d)
	}
}

func TestDiffStagesAlignedByName(t *testing.T) {
	build := func(idx int) fingerprint.Stage {
		return stage(idx, "build", step(1, 1, "FROM", "FROM golang AS build"), step(2, 2, "RUN", "RUN go build"))
	}
	runtime := func(idx int) fingerprint.Stage {
		return stage(idx, "runtime", step(3, 4, "FROM", "FROM alpine AS runtime"), step(4, 5, "RUN", "RUN true"))
	}
	base := fp(build(0), runtime(1))
	cur := fp(runtime(0), build(1))
	cur.Stages[0].Steps[0].Step, cur.Stages[0].Steps[1].Step = 1, 2
	cur.Stages[1].Steps[0].Step, cur.Stages[1].Steps[1].Step = 3, 4

	got := DiffSteps(cur, base)
	if len(got) != 4 {
		t.Fatalf("got %d diffs, want 4: %+v", len(got), got)
	}
	for n, d := range got {
		if d.Step != n {
			t.Errorf("diff keyed %d has Step %d", n, d.Step)
		}
		unchanged(t, d)
	}
}

func TestDiffUnnamedStagesAlignedByPosition(t *testing.T) {
	base := fp(stage(0, "", step(1, 1, "FROM", "FROM alpine"), step(2, 2, "RUN", "RUN a")))
	cur := fp(stage(0, "", step(1, 1, "FROM", "FROM alpine"), step(2, 2, "RUN", "RUN b")))
	d := DiffSteps(cur, base)[2]
	if !d.Instruction.Changed || d.Instruction.Change != ChangeText {
		t.Errorf("diff = %+v, want a text change", d)
	}
}

func TestDiffInstructionText(t *testing.T) {
	base := fp(stage(0, "", step(1, 1, "FROM", "FROM alpine"), step(2, 2, "RUN", "RUN make"), step(3, 3, "RUN", "RUN true")))
	cur := fp(stage(0, "", step(1, 1, "FROM", "FROM alpine"), step(2, 2, "RUN", "RUN make all"), step(3, 3, "RUN", "RUN true")))
	got := DiffSteps(cur, base)

	unchanged(t, got[1])
	want := InstructionDiff{Changed: true, Change: ChangeText, BeforeLine: 2, Before: "RUN make", After: "RUN make all"}
	for _, n := range []int{2, 3} {
		if !reflect.DeepEqual(got[n].Instruction, want) {
			t.Errorf("step %d: instruction = %+v, want %+v", n, got[n].Instruction, want)
		}
	}
}

func TestDiffInsertedRemoved(t *testing.T) {
	t.Run("inserted", func(t *testing.T) {
		base := fp(stage(0, "", step(1, 1, "FROM", "FROM alpine"), step(2, 2, "COPY", "COPY . .")))
		cur := fp(stage(0, "", step(1, 1, "FROM", "FROM alpine"), step(2, 2, "RUN", "RUN apk add git"), step(3, 3, "COPY", "COPY . .")))
		got := DiffSteps(cur, base)
		unchanged(t, got[1])
		want := InstructionDiff{Changed: true, Change: ChangeInserted, BeforeLine: 2, After: "RUN apk add git"}
		for _, n := range []int{2, 3} {
			if !reflect.DeepEqual(got[n].Instruction, want) {
				t.Errorf("step %d: instruction = %+v, want %+v", n, got[n].Instruction, want)
			}
		}
	})
	t.Run("removed", func(t *testing.T) {
		base := fp(stage(0, "", step(1, 1, "FROM", "FROM alpine"), step(2, 2, "RUN", "RUN apk add git"), step(3, 3, "COPY", "COPY . .")))
		cur := fp(stage(0, "", step(1, 1, "FROM", "FROM alpine"), step(2, 2, "COPY", "COPY . .")))
		got := DiffSteps(cur, base)
		unchanged(t, got[1])
		want := InstructionDiff{Changed: true, Change: ChangeRemoved, BeforeLine: 2, Before: "RUN apk add git"}
		if !reflect.DeepEqual(got[2].Instruction, want) {
			t.Errorf("instruction = %+v, want %+v", got[2].Instruction, want)
		}
	})
	t.Run("new stage", func(t *testing.T) {
		base := fp(stage(0, "build", step(1, 1, "FROM", "FROM alpine AS build")))
		cur := fp(stage(0, "build", step(1, 1, "FROM", "FROM alpine AS build")),
			stage(1, "test", step(2, 3, "FROM", "FROM build AS test"), step(3, 4, "RUN", "RUN test")))
		got := DiffSteps(cur, base)
		unchanged(t, got[1])
		want := InstructionDiff{Changed: true, Change: ChangeInserted, BeforeLine: 3, After: "FROM build AS test"}
		for _, n := range []int{2, 3} {
			if !reflect.DeepEqual(got[n].Instruction, want) {
				t.Errorf("step %d: instruction = %+v, want %+v", n, got[n].Instruction, want)
			}
		}
	})
}

func TestDiffEnvValue(t *testing.T) {
	envBase := withValues(step(2, 2, "ENV", "ENV MODE=…"), "MODE", "hmac:prod")
	envBase.Instruction.Digest = "hmac:env-prod"
	envCur := withValues(step(2, 2, "ENV", "ENV MODE=…"), "MODE", "hmac:dev")
	envCur.Instruction.Digest = "hmac:env-dev"
	runBase := withValues(step(3, 3, "RUN", "RUN make"), "MODE", "hmac:prod")
	runCur := withValues(step(3, 3, "RUN", "RUN make"), "MODE", "hmac:dev")
	want := InstructionDiff{Changed: true, Change: ChangeValue, Keys: []string{"MODE"}, BeforeLine: 2, Before: "ENV MODE=…", After: "ENV MODE=…"}

	t.Run("instruction digest covers the value", func(t *testing.T) {
		base := fp(stage(0, "", step(1, 1, "FROM", "FROM alpine"), envBase, runBase))
		cur := fp(stage(0, "", step(1, 1, "FROM", "FROM alpine"), envCur, runCur))
		got := DiffSteps(cur, base)[3]
		if !reflect.DeepEqual(got.Instruction, want) {
			t.Errorf("instruction = %+v, want %+v", got.Instruction, want)
		}
	})
	t.Run("value seen only by the RUN", func(t *testing.T) {
		envB, envC := envBase, envCur
		envB.Values, envC.Values = nil, nil
		envC.Instruction.Digest = envB.Instruction.Digest
		base := fp(stage(0, "", step(1, 1, "FROM", "FROM alpine"), envB, runBase))
		cur := fp(stage(0, "", step(1, 1, "FROM", "FROM alpine"), envC, runCur))
		got := DiffSteps(cur, base)
		unchanged(t, got[2])
		if !reflect.DeepEqual(got[3].Instruction, want) {
			t.Errorf("instruction = %+v, want %+v", got[3].Instruction, want)
		}
	})
}

func TestDiffSelection(t *testing.T) {
	k, err := fingerprint.NewKeyer(make([]byte, fingerprint.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	file := func(p, body string, mode uint16) buildcontext.Entry {
		return buildcontext.Entry{Path: p, Type: buildcontext.TypeFile, Mode: mode, Size: int64(len(body)), Content: sha256.Sum256([]byte(body))}
	}
	dir := func(p string) buildcontext.Entry {
		return buildcontext.Entry{Path: p, Type: buildcontext.TypeDir, Mode: 0o755}
	}
	table := func(entries ...buildcontext.Entry) *fingerprint.Context {
		t := &buildcontext.Table{Entries: append([]buildcontext.Entry{{Type: buildcontext.TypeDir}}, entries...), ModesReliable: true, XattrsRecorded: true}
		c := fingerprint.EncodeContext(t, k)
		return &c
	}
	copyApp := func(digest string) fingerprint.Step {
		s := step(2, 2, "COPY", "COPY app /app")
		s.Inputs = &fingerprint.Inputs{
			Sources: []fingerprint.Source{{From: "context", Patterns: []string{"app"}}},
			Selection: &fingerprint.Selection{
				Selector: fingerprint.Selector{Src: []string{"app"}, Exclude: []string{}, Follow: true},
				Digest:   digest,
			},
		}
		return s
	}
	base := fp(stage(0, "", step(1, 1, "FROM", "FROM alpine"), copyApp("hmac:a"), step(3, 3, "RUN", "RUN true")))
	base.Context = table(dir("app"), file("app/a.txt", "1", 0o644), file("app/b.txt", "1", 0o644), file("other.txt", "1", 0o644))
	cur := fp(stage(0, "", step(1, 1, "FROM", "FROM alpine"), copyApp("hmac:b"), step(3, 3, "RUN", "RUN true")))
	cur.Context = table(dir("app"), file("app/a.txt", "2", 0o644), file("app/c.txt", "1", 0o755), file("other.txt", "2", 0o644))

	got := DiffSteps(cur, base)
	want := &fingerprint.ContextDiff{Comparable: true, Changes: []fingerprint.PathChange{
		{Path: "app/a.txt", Class: fingerprint.ChangeContent},
		{Path: "app/b.txt", Class: fingerprint.ChangeRemoved},
		{Path: "app/c.txt", Class: fingerprint.ChangeAdded},
	}}
	if !reflect.DeepEqual(got[2].Selection, want) {
		t.Errorf("selection = %+v, want %+v", got[2].Selection, want)
	}
	if got[2].Instruction.Changed {
		t.Errorf("instruction = %+v, want unchanged", got[2].Instruction)
	}
	if got[3].Selection != nil {
		t.Errorf("RUN selection = %+v, want nil", got[3].Selection)
	}

	t.Run("equal selection digests", func(t *testing.T) {
		cur := fp(stage(0, "", step(1, 1, "FROM", "FROM alpine"), copyApp("hmac:a")))
		cur.Context = table(dir("app"), file("app/a.txt", "1", 0o644), file("app/b.txt", "1", 0o644), file("other.txt", "2", 0o644))
		got := DiffSteps(cur, base)[2].Selection
		if got == nil || !got.Comparable || !got.Empty() {
			t.Errorf("selection = %+v, want comparable and empty", got)
		}
	})
	t.Run("baseline without a context table", func(t *testing.T) {
		b := *base
		b.Context = nil
		got := DiffSteps(cur, &b)[2].Selection
		if got == nil || got.Comparable {
			t.Errorf("selection = %+v, want not comparable", got)
		}
	})
}

func TestDiffCLIArg(t *testing.T) {
	mk := func(digest string) *fingerprint.Fingerprint {
		f := fp(stage(0, "",
			step(1, 2, "FROM", "FROM alpine"),
			withValues(step(2, 3, "ARG", "ARG V"), "V", digest),
			withValues(step(3, 4, "RUN", "RUN echo $V"), "V", digest),
		))
		f.Build.Args = map[string]fingerprint.Arg{
			"V":     {Digest: digest, Origin: fingerprint.OriginCLI},
			"OTHER": {Digest: digest, Origin: fingerprint.OriginCLI},
		}
		return f
	}
	got := DiffSteps(mk("hmac:2"), mk("hmac:1"))
	unchanged(t, got[1])
	for _, n := range []int{2, 3} {
		d := got[n]
		if !reflect.DeepEqual(d.Args, []string{"V"}) {
			t.Errorf("step %d: args = %v, want [V]", n, d.Args)
		}
		if d.Instruction.Changed {
			t.Errorf("step %d: instruction = %+v, want unchanged (a CLI value is not an instruction change)", n, d.Instruction)
		}
	}
}

func TestDiffBaseImageAndNamedContext(t *testing.T) {
	mk := func(digest string) *fingerprint.Fingerprint {
		s := stage(0, "", step(1, 1, "FROM", "FROM alpine"), step(2, 2, "COPY", "COPY --from=extra / /"), step(3, 3, "RUN", "RUN true"))
		s.Base = fingerprint.Base{Written: "alpine", Digest: digest}
		s.Steps[1].Inputs = &fingerprint.Inputs{Sources: []fingerprint.Source{{From: "extra", Patterns: []string{"/"}}}}
		f := fp(s)
		f.Build.NamedContexts = []fingerprint.NamedContext{{Name: "extra"}}
		return f
	}
	got := DiffSteps(mk("sha256:2"), mk("sha256:1"))
	for n := 1; n <= 3; n++ {
		if !got[n].BaseImage {
			t.Errorf("step %d: BaseImage false, want true", n)
		}
		if got[n].NamedContext != (n == 2) {
			t.Errorf("step %d: NamedContext = %v", n, got[n].NamedContext)
		}
	}
	if same := DiffSteps(mk("sha256:1"), mk("sha256:1")); same[1].BaseImage {
		t.Error("BaseImage set for equal digests")
	}
}

func TestDiffNotComparableAcrossKeys(t *testing.T) {
	mk := func() *fingerprint.Fingerprint {
		return fp(stage(0, "", step(1, 1, "FROM", "FROM alpine"), step(2, 2, "RUN", "RUN make")))
	}
	for name, change := range map[string]func(*fingerprint.Fingerprint){
		"key id":                func(f *fingerprint.Fingerprint) { f.DigestKey.ID = "k1:0000000000000002" },
		"no key":                func(f *fingerprint.Fingerprint) { f.DigestKey = fingerprint.DigestKey{} },
		"instruction algorithm": func(f *fingerprint.Fingerprint) { f.Algorithms.Instruction = "cb-instr/2" },
		"value algorithm":       func(f *fingerprint.Fingerprint) { f.Algorithms.Value = "cb-value/2" },
		"file algorithm":        func(f *fingerprint.Fingerprint) { f.Algorithms.File = "cb-file/2" },
	} {
		t.Run(name, func(t *testing.T) {
			base, cur := mk(), mk()
			change(base)
			cur.Stages[0].Steps[1].Instruction.Digest = "hmac:other"
			got := DiffSteps(cur, base)
			if len(got) != 2 {
				t.Fatalf("got %d diffs, want 2", len(got))
			}
			for n, d := range got {
				if d.Comparable || d.Instruction.Changed || d.Step != n {
					t.Errorf("step %d: diff = %+v, want not comparable and nothing else", n, d)
				}
			}
		})
	}
}

func TestDiffNilBaseline(t *testing.T) {
	cur := fp(stage(0, "", step(1, 1, "FROM", "FROM alpine")))
	if got := DiffSteps(cur, nil); len(got) != 1 || got[1].Comparable {
		t.Errorf("DiffSteps(cur, nil) = %+v, want one not-comparable diff", got)
	}
	if got := DiffSteps(nil, cur); len(got) != 0 {
		t.Errorf("DiffSteps(nil, base) = %+v, want empty", got)
	}
}
