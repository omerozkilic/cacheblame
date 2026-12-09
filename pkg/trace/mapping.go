package trace

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
)

// Mapping methods (design §2.3, D3). A step's method caps the confidence of
// the causes found for it.
const (
	MethodProvenance = "provenance" // provenance digestMapping and source locations
	MethodName       = "name"       // vertex names matched against the Dockerfile model
	MethodMixed      = "mixed"      // Mapping.Method only: steps were mapped both ways
)

// Mapping is the result of mapping a build's vertices to cacheblame's
// Dockerfile steps. It holds step numbers, flags, times and digests only:
// never vertex names, instruction text or values.
type Mapping struct {
	// Steps holds the status of every step that has a BuildKit vertex,
	// ascending by step. ARG, ENV and other metadata-only instructions and
	// FROM <stage> have none and are not listed.
	Steps []StepStatus
	// Unmapped counts step vertices ("[stage i/n] …") that no method mapped
	// to a step. The analysis is then incomplete (design §5.6).
	Unmapped int
	// Method is MethodProvenance or MethodName when every step was mapped
	// the same way, MethodMixed otherwise, and "" when nothing was mapped.
	Method string
	// Vertices maps a vertex digest to the steps it was mapped to,
	// ascending. A FROM vertex shared by several stages maps to each of
	// their FROM steps.
	Vertices map[string][]int

	from map[string]bool // vertices mapped to FROM steps: source vertices
}

// Map maps the vertices of t to the steps of plan: by the provenance
// digestMapping and source locations first, then, for vertices the
// provenance does not place (gateway frontends, failed builds, no history),
// by matching vertex names against the steps (design §2.3). prov may be nil.
//
// Name matching compares the instruction text expanded with the build's
// values in memory; the result holds none of it.
func Map(t *BuildTrace, plan *dockerfile.Plan, prov *Provenance) Mapping {
	m := Mapping{Vertices: map[string][]int{}, from: map[string]bool{}}
	method := map[int]string{}
	assign := func(d string, steps []int, how string) {
		for _, n := range steps {
			if !slices.Contains(m.Vertices[d], n) {
				m.Vertices[d] = append(m.Vertices[d], n)
			}
			if method[n] != MethodProvenance {
				method[n] = how
			}
			if plan.Steps[n-1].Instr == nil {
				m.from[d] = true
			}
		}
		slices.Sort(m.Vertices[d])
	}

	var pending []string // step vertices left for name matching
	for _, d := range t.Order {
		if steps := provenanceSteps(d, plan, prov); len(steps) > 0 {
			assign(d, steps, MethodProvenance)
			continue
		}
		if _, ok := parseStepVertexName(t.Vertices[d].Name()); ok {
			pending = append(pending, d)
		}
	}

	candidates := map[string][]int{}
	for _, d := range pending {
		v := t.Vertices[d]
		var cs []int
		for _, st := range plan.Steps {
			if st.MatchesVertexName(v.Name()) {
				cs = append(cs, st.Number)
			}
		}
		text, _ := parseStepVertexName(v.Name())
		switch {
		case len(cs) == 0:
			m.Unmapped++
		case len(cs) == 1 || strings.HasPrefix(text, "FROM "):
			// One FROM vertex is shared by every stage with the same base.
			assign(d, cs, MethodName)
		default:
			candidates[d] = cs
		}
	}
	resolveByInputs(t, plan, candidates,
		func(d string) []int { return m.Vertices[d] },
		func(d string, n int) { assign(d, []int{n}, MethodName) })
	m.Unmapped += len(candidates)

	byStep := map[int][]*Vertex{}
	for _, d := range t.Order {
		for _, n := range m.Vertices[d] {
			byStep[n] = append(byStep[n], t.Vertices[d])
		}
	}
	for _, st := range plan.Steps {
		if vs := byStep[st.Number]; len(vs) > 0 {
			s := mergeStatus(vs, st.Instr == nil)
			s.Step, s.Method = st.Number, method[st.Number]
			m.Steps = append(m.Steps, s)
		}
	}
	for _, s := range m.Steps {
		switch {
		case m.Method == "":
			m.Method = s.Method
		case m.Method != s.Method:
			m.Method = MethodMixed
		}
	}
	return m
}

// provenanceSteps returns the steps whose first line lies in the source
// ranges provenance records for vertex d.
func provenanceSteps(d string, plan *dockerfile.Plan, prov *Provenance) []int {
	if prov == nil {
		return nil
	}
	llbStep, ok := prov.DigestMapping[d]
	if !ok {
		return nil
	}
	var steps []int
	for _, r := range prov.StepLocations[llbStep] {
		for _, st := range plan.Steps {
			if l := st.Location.StartLine; l >= r.StartLine && l <= r.EndLine && !slices.Contains(steps, st.Number) {
				steps = append(steps, st.Number)
			}
		}
	}
	slices.Sort(steps)
	return steps
}

// resolveByInputs settles vertices whose name matches several steps, which
// happens when two stages print the same label: a candidate is kept when one
// of the vertex's inputs is mapped to the step BuildKit counted just before
// it in the same stage. It repeats until nothing changes and leaves the
// vertices it cannot settle in candidates.
func resolveByInputs(t *BuildTrace, plan *dockerfile.Plan, candidates map[string][]int,
	mappedTo func(d string) []int, assign func(d string, n int)) {
	for progress := true; progress; {
		progress = false
		for _, d := range slices.Sorted(maps.Keys(candidates)) {
			var kept []int
			for _, n := range candidates[d] {
				pred := predecessor(plan, n)
				if pred == 0 {
					continue
				}
				if slices.ContainsFunc(t.Vertices[d].Inputs, func(in string) bool { return slices.Contains(mappedTo(in), pred) }) {
					kept = append(kept, n)
				}
			}
			if len(kept) == 1 {
				assign(d, kept[0])
				delete(candidates, d)
				progress = true
			}
		}
	}
}

// predecessor returns the step BuildKit counted just before step n in the
// same stage, or 0 when n is the first counted step.
func predecessor(plan *dockerfile.Plan, n int) int {
	st := plan.Steps[n-1]
	for i := n - 2; i >= 0; i-- {
		p := plan.Steps[i]
		if p.StageIndex != st.StageIndex {
			break
		}
		if p.BuildKitOrdinal != 0 && p.BuildKitOrdinal == st.BuildKitOrdinal-1 {
			return p.Number
		}
	}
	return 0
}

// mergeStatus merges the vertices of one step: several for a multi-platform
// build. A FROM step is cached when its base resolved: the docker driver
// reports image sources as not cached even when nothing changed.
func mergeStatus(vs []*Vertex, from bool) StepStatus {
	s := StepStatus{Cached: true}
	var started, completed *time.Time
	notRun := false
	for _, v := range vs {
		started, completed = earliest(started, v.Started), latest(completed, v.Completed)
		if v.Failed && !v.Canceled {
			s.Failed = true
		}
		cached := v.Cached || (from && !v.Failed && v.Completed != nil)
		if !cached {
			s.Cached = false
		}
		if v.Canceled || (!cached && v.Started == nil) {
			notRun = true
		}
	}
	if s.Failed {
		s.Cached = false
	}
	s.NotRun = notRun && !s.Failed && !s.Cached
	if started != nil {
		at := *started
		s.StartedAt = &at
		if completed != nil && completed.After(at) {
			s.DurationMs = completed.Sub(at).Milliseconds()
		}
	}
	return s
}

// stepVertexPattern matches BuildKit's numbered step vertices:
// "[platform stage i/n] TEXT", the platform and stage being optional.
var stepVertexPattern = regexp.MustCompile(`^\[(?:[^\]]* )?\d+/\d+\] (.*)$`)

// parseStepVertexName returns the instruction text of a step vertex name.
func parseStepVertexName(name string) (string, bool) {
	m := stepVertexPattern.FindStringSubmatch(name)
	if m == nil {
		return "", false
	}
	return m[1], true
}
