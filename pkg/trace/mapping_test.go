package trace

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
)

// fixtureOptions are the build options of the recorded captures (README):
// CB_ARG=synthetic-1 everywhere but fail-docker, and the named context of
// mstage-bk0270 and cacheimport/missing-registry.
func fixtureOptions(t *testing.T, cmdline string) dockerfile.BuildOptions {
	t.Helper()
	b := string(readFixture(t, cmdline))
	opt := dockerfile.BuildOptions{BuildArgs: map[string]string{}}
	if strings.Contains(b, "CB_ARG=synthetic-1") {
		opt.BuildArgs["CB_ARG"] = syntheticArg
	}
	if strings.Contains(b, "--build-context busybox:1.37=") {
		opt.NamedContexts = []string{"busybox:1.37"}
	}
	if strings.Contains(b, "--target deps") {
		opt.Target = "deps"
	}
	if strings.Contains(b, "--platform linux/386") {
		opt.Platform = "linux/386"
	}
	return opt
}

func fixturePlan(t *testing.T, context string, opt dockerfile.BuildOptions) *dockerfile.Plan {
	t.Helper()
	f, err := dockerfile.Parse("Dockerfile", readFixture(t, "contexts/"+context+"/Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.Plan(opt)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// stepVertexDigests returns the digests of the "[stage i/n] TEXT" vertices.
func stepVertexDigests(tr *BuildTrace) []string {
	var out []string
	for _, d := range tr.Order {
		if stepVertexName.MatchString(tr.Vertices[d].Name()) {
			out = append(out, d)
		}
	}
	return out
}

func stepNumbers(m Mapping) []int {
	out := make([]int, 0, len(m.Steps))
	for _, s := range m.Steps {
		out = append(out, s.Step)
	}
	return out
}

func stepStatus(t *testing.T, m Mapping, step int) StepStatus {
	t.Helper()
	for _, s := range m.Steps {
		if s.Step == step {
			return s
		}
	}
	t.Fatalf("step %d not in mapping %v", step, stepNumbers(m))
	return StepStatus{}
}

// checkEveryStepVertexMapped asserts that each step vertex of the trace maps
// to at least one step and that each step's vertex name matches the step.
func checkEveryStepVertexMapped(t *testing.T, tr *BuildTrace, plan *dockerfile.Plan, m Mapping) {
	t.Helper()
	for _, d := range stepVertexDigests(tr) {
		steps := m.Vertices[d]
		if len(steps) == 0 {
			t.Errorf("step vertex %q is not mapped", tr.Vertices[d].Name())
			continue
		}
		for _, n := range steps {
			if st := plan.Steps[n-1]; !st.MatchesVertexName(tr.Vertices[d].Name()) {
				t.Errorf("vertex %q mapped to %v", tr.Vertices[d].Name(), st)
			}
		}
	}
	if m.Unmapped != 0 {
		t.Errorf("Unmapped = %d, want 0", m.Unmapped)
	}
}

func TestMapProvenanceAllSteps(t *testing.T) {
	for _, c := range []string{"mstage-docker", "mstage-dc", "mstage-bk0270"} {
		t.Run(c, func(t *testing.T) {
			tr := parseFixture(t, c+"/b2.rawjson", SourceRawJSON)
			plan := fixturePlan(t, "mstage", fixtureOptions(t, c+"/b2.cmdline"))
			m := Map(tr, plan, decodeProvenanceFixture(t, c+"/b2.provenance.json"))

			if m.Method != MethodProvenance {
				t.Errorf("Method = %q, want %q", m.Method, MethodProvenance)
			}
			checkEveryStepVertexMapped(t, tr, plan, m)
			// Every step with a BuildKit vertex is mapped: FROM <stage> and
			// ARG have none, and in mstage-bk0270 the FROM lines are replaced
			// by the named context.
			want := []int{1, 2, 3, 4, 5, 6, 7, 8, 11, 12, 13}
			if c == "mstage-bk0270" {
				want = []int{2, 3, 4, 6, 7, 8, 11, 12, 13}
			}
			if got := stepNumbers(m); !slices.Equal(got, want) {
				t.Errorf("steps = %v, want %v", got, want)
			}
			for _, s := range m.Steps {
				if s.Method != MethodProvenance {
					t.Errorf("step %d method %q", s.Step, s.Method)
				}
			}
			// b.txt changed: deps COPY and everything after it re-ran.
			for _, n := range []int{2, 3, 4, 6} {
				if s := stepStatus(t, m, n); !s.Cached || s.Failed || s.NotRun {
					t.Errorf("step %d = %+v, want cached", n, s)
				}
			}
			for _, n := range []int{7, 8, 11, 12, 13} {
				s := stepStatus(t, m, n)
				if s.Cached || s.Failed || s.NotRun || s.StartedAt == nil || s.DurationMs < 0 {
					t.Errorf("step %d = %+v, want executed", n, s)
				}
			}
		})
	}
}

func TestMapGatewayFallsBackToNames(t *testing.T) {
	tr := parseFixture(t, "syntax110-docker/b2.rawjson", SourceRawJSON)
	plan := fixturePlan(t, "unnamed", fixtureOptions(t, "syntax110-docker/b2.cmdline"))
	prov := decodeProvenanceFixture(t, "syntax110-docker/b2.provenance.json")
	m := Map(tr, plan, prov)

	if m.Method != MethodName {
		t.Errorf("Method = %q, want %q", m.Method, MethodName)
	}
	checkEveryStepVertexMapped(t, tr, plan, m)
	// Steps 2 (ARG) and 3 (ENV) have no vertex; step 10 is the FROM of
	// stage-1, which shares the vertex of step 1.
	if got, want := stepNumbers(m), []int{1, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13}; !slices.Equal(got, want) {
		t.Errorf("steps = %v, want %v", got, want)
	}
	for _, s := range m.Steps {
		if s.Method != MethodName {
			t.Errorf("step %d method %q", s.Step, s.Method)
		}
	}
}

func TestMapFailedBuildByNames(t *testing.T) {
	for _, path := range []string{"fail-docker/b1.rawjson", "fail-docker/b1.historylogs.rawjson"} {
		t.Run(path, func(t *testing.T) {
			tr := parseFixture(t, path, SourceRawJSON)
			plan := fixturePlan(t, "fail", fixtureOptions(t, "fail-docker/b1.cmdline"))
			m := Map(tr, plan, nil)

			if m.Method != MethodName {
				t.Errorf("Method = %q, want %q", m.Method, MethodName)
			}
			checkEveryStepVertexMapped(t, tr, plan, m)
			// ok: FROM 1, RUN 2; bad: FROM 3, COPY 4, RUN 5; stage-2: FROM ok 6, COPY 7.
			if got, want := stepNumbers(m), []int{1, 2, 3, 4, 5, 7}; !slices.Equal(got, want) {
				t.Fatalf("steps = %v, want %v", got, want)
			}
			if s := stepStatus(t, m, 5); !s.Failed || s.NotRun || s.Cached {
				t.Errorf("failing RUN = %+v, want failed", s)
			}
			if s := stepStatus(t, m, 2); s.Failed || !s.NotRun || s.Cached {
				t.Errorf("canceled RUN = %+v, want not run", s)
			}
			if s := stepStatus(t, m, 7); s.Failed || !s.NotRun || s.Cached || s.StartedAt != nil {
				t.Errorf("COPY --from=bad = %+v, want not run", s)
			}
			if s := stepStatus(t, m, 4); s.Failed || s.NotRun || s.Cached {
				t.Errorf("COPY a.txt = %+v, want executed", s)
			}
		})
	}
}

func TestSharedFromVertexMapsToBothStages(t *testing.T) {
	tr := parseFixture(t, "mstage-docker/b2.rawjson", SourceRawJSON)
	plan := fixturePlan(t, "mstage", fixtureOptions(t, "mstage-docker/b2.cmdline"))
	from := vertexByName(t, tr, "[deps 1/4] FROM docker.io/library/busybox:1.37@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec")
	for name, prov := range map[string]*Provenance{
		"provenance": decodeProvenanceFixture(t, "mstage-docker/b2.provenance.json"),
		"name":       nil,
	} {
		t.Run(name, func(t *testing.T) {
			m := Map(tr, plan, prov)
			if got := m.Vertices[from.Digest]; !slices.Equal(got, []int{1, 5}) {
				t.Errorf("FROM vertex steps = %v, want [1 5]", got)
			}
			for _, n := range []int{1, 5} {
				// The docker driver reports image sources as not cached even
				// when nothing changed; a resolved base counts as cached.
				if s := stepStatus(t, m, n); !s.Cached || s.Method != name {
					t.Errorf("FROM step %d = %+v", n, s)
				}
			}
		})
	}
}

func TestMapDuplicateTextByInputs(t *testing.T) {
	t.Run("nosyntax-docker", func(t *testing.T) {
		tr := parseFixture(t, "nosyntax-docker/b2.rawjson", SourceRawJSON)
		plan := fixturePlan(t, "nosyntax", fixtureOptions(t, "nosyntax-docker/b2.cmdline"))
		m := Map(tr, plan, nil)
		checkEveryStepVertexMapped(t, tr, plan, m)
		// The two identical RUNs (lines 7 and 9) and COPYs (lines 6 and 11)
		// map to distinct steps.
		byLine := map[int]int{}
		for _, steps := range m.Vertices {
			for _, n := range steps {
				if _, dup := byLine[plan.Steps[n-1].Location.StartLine]; dup {
					t.Errorf("line %d mapped twice", plan.Steps[n-1].Location.StartLine)
				}
				byLine[plan.Steps[n-1].Location.StartLine] = n
			}
		}
		for _, line := range []int{6, 7, 9, 11} {
			if _, ok := byLine[line]; !ok {
				t.Errorf("line %d not mapped (mapped lines %v)", line, slices.Sorted(maps.Keys(byLine)))
			}
		}
	})

	// Stage 0 is named "stage-1", the label BuildKit gives the unnamed stage
	// 1: both print "[stage-1 3/4] RUN echo hi". Only the inputs tell them
	// apart.
	t.Run("same label", func(t *testing.T) {
		src := "FROM busybox AS stage-1\nWORKDIR /a\nRUN echo hi\nRUN true\n\nFROM busybox\nWORKDIR /b\nRUN echo hi\nCOPY --from=0 /a /a\n"
		f, err := dockerfile.Parse("Dockerfile", []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		plan, err := f.Plan(dockerfile.BuildOptions{})
		if err != nil {
			t.Fatal(err)
		}
		d := func(c byte) string { return "sha256:" + strings.Repeat(string(c), 64) }
		lines := []string{
			fmt.Sprintf(`{"vertexes":[{"digest":%q,"name":"[stage-1 1/4] FROM docker.io/library/busybox:latest"}]}`, d('f')),
			fmt.Sprintf(`{"vertexes":[{"digest":%q,"inputs":[%q],"name":"[stage-1 2/4] WORKDIR /a"}]}`, d('a'), d('f')),
			fmt.Sprintf(`{"vertexes":[{"digest":%q,"inputs":[%q],"name":"[stage-1 2/4] WORKDIR /b"}]}`, d('b'), d('f')),
			// Listed before the WORKDIRs they depend on are matched.
			fmt.Sprintf(`{"vertexes":[{"digest":%q,"inputs":[%q],"name":"[stage-1 3/4] RUN echo hi"}]}`, d('2'), d('b')),
			fmt.Sprintf(`{"vertexes":[{"digest":%q,"inputs":[%q],"name":"[stage-1 3/4] RUN echo hi"}]}`, d('1'), d('a')),
			fmt.Sprintf(`{"vertexes":[{"digest":%q,"inputs":[%q],"name":"[stage-1 4/4] RUN true"}]}`, d('t'), d('1')),
			fmt.Sprintf(`{"vertexes":[{"digest":%q,"inputs":[%q,%q],"name":"[stage-1 4/4] COPY --from=0 /a /a"}]}`, d('c'), d('2'), d('t')),
		}
		tr, err := ParseStream(strings.NewReader(strings.Join(lines, "\n")), SourceRawJSON)
		if err != nil {
			t.Fatal(err)
		}
		m := Map(tr, plan, nil)
		want := map[string][]int{d('f'): {1, 5}, d('a'): {2}, d('b'): {6}, d('1'): {3}, d('2'): {7}, d('t'): {4}, d('c'): {8}}
		if !maps.EqualFunc(m.Vertices, want, slices.Equal[[]int]) {
			t.Errorf("Vertices = %v, want %v", m.Vertices, want)
		}
		if m.Unmapped != 0 {
			t.Errorf("Unmapped = %d", m.Unmapped)
		}
	})
}

func TestMapUnmatchedStepVertexIsUnmapped(t *testing.T) {
	tr := parseFixture(t, "mstage-docker/b2.rawjson", SourceRawJSON)
	// Without the build arg the final RUN's expanded text differs.
	plan := fixturePlan(t, "mstage", dockerfile.BuildOptions{})
	m := Map(tr, plan, nil)
	if m.Unmapped != 1 {
		t.Errorf("Unmapped = %d, want 1", m.Unmapped)
	}
	if slices.Contains(stepNumbers(m), 13) {
		t.Errorf("step 13 mapped without a matching vertex: %v", stepNumbers(m))
	}
}

func TestMapMixedMethods(t *testing.T) {
	tr := parseFixture(t, "mstage-docker/b2.rawjson", SourceRawJSON)
	plan := fixturePlan(t, "mstage", fixtureOptions(t, "mstage-docker/b2.cmdline"))
	prov := decodeProvenanceFixture(t, "mstage-docker/b2.provenance.json")
	run := vertexByName(t, tr, `[final 3/3] RUN echo "synthetic-1" | wc -c > arg.len && cat c.txt`)
	delete(prov.DigestMapping, run.Digest)
	m := Map(tr, plan, prov)
	if m.Method != MethodMixed {
		t.Errorf("Method = %q, want %q", m.Method, MethodMixed)
	}
	if s := stepStatus(t, m, 13); s.Method != MethodName {
		t.Errorf("step 13 method = %q, want %q", s.Method, MethodName)
	}
	checkEveryStepVertexMapped(t, tr, plan, m)
}

func TestFallbackExpandsInMemoryOnly(t *testing.T) {
	tr := parseFixture(t, "syntax110-docker/b2.rawjson", SourceRawJSON)
	plan := fixturePlan(t, "unnamed", fixtureOptions(t, "syntax110-docker/b2.cmdline"))
	m := Map(tr, plan, decodeProvenanceFixture(t, "syntax110-docker/b2.provenance.json"))
	if len(m.Steps) == 0 {
		t.Fatal("nothing mapped")
	}
	for _, out := range []string{fmt.Sprintf("%+v", m), fmt.Sprintf("%#v", m), fmt.Sprint(m)} {
		for _, secret := range []string{syntheticArg, "heredoc", "RUN", "COPY"} {
			if strings.Contains(out, secret) {
				t.Errorf("formatted mapping contains %q: %s", secret, out)
			}
		}
	}
}
