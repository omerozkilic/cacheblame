package analyze

import (
	"slices"

	"github.com/omerozkilic/cacheblame/pkg/report"
)

// missed reports whether mapped step n ran instead of being cached.
func (c *ruleCtx) missed(n int) bool {
	s, ok := c.status[n]
	return ok && !s.Cached && !s.NotRun
}

// consequences lists the steps that missed besides the first miss and why
// (design §5.6): a missed parent step in the same stage, a missed step of an
// upstream stage (with CB101 when a cause says so), or a miss root of its
// own.
func (c *ruleCtx) consequences(first int, causes []report.Cause) *report.Consequences {
	out := &report.Consequences{RerunSteps: []int{}}
	for _, s := range c.in.Mapping.Steps {
		if s.Step != first && c.missed(s.Step) {
			out.RerunSteps = append(out.RerunSteps, s.Step)
		}
	}
	slices.Sort(out.RerunSteps)
	for _, n := range append([]int{first}, out.RerunSteps...) {
		if st := c.planStep(n); st != nil && !slices.Contains(out.Stages, st.StageName) {
			out.Stages = append(out.Stages, st.StageName)
		}
	}
	for _, n := range out.RerunSteps {
		cq := report.Consequence{StepRef: c.stepRef(n), Because: c.because(n)}
		if cq.Because.Kind == report.BecauseUpstreamStage && slices.ContainsFunc(causes, func(x report.Cause) bool {
			return x.Code == "CB101" && x.Step == n
		}) {
			cq.Because.Code = "CB101"
		}
		out.Steps = append(out.Steps, cq)
	}
	return out
}

// because says why the non-first step n re-ran.
func (c *ruleCtx) because(n int) report.Because {
	if c.roots[n] {
		return report.Because{Kind: report.BecauseIndependentMiss}
	}
	same, other := c.missedInputs(n)
	switch {
	case len(same) > 0:
		return report.Because{Kind: report.BecauseParentStep, Step: slices.Max(same)}
	case len(other) > 0:
		up := slices.Max(other)
		b := report.Because{Kind: report.BecauseUpstreamStage, Step: c.origin(up, map[int]bool{n: true})}
		if st := c.planStep(up); st != nil {
			b.Stage = st.StageName
		}
		return b
	}
	// No input information (the vertices were not read): the nearest
	// missed step above it in the same stage, if any.
	if st := c.planStep(n); st != nil {
		for m := n - 1; m >= 1; m-- {
			p := c.planStep(m)
			if p.StageIndex != st.StageIndex {
				break
			}
			if c.missed(m) {
				return report.Because{Kind: report.BecauseParentStep, Step: m}
			}
		}
	}
	return report.Because{Kind: report.BecauseIndependentMiss}
}

// missedInputs returns the missed steps whose vertices are inputs of step
// n's vertices, split by whether they are in n's stage.
func (c *ruleCtx) missedInputs(n int) (same, other []int) {
	if c.in.Trace == nil {
		return nil, nil
	}
	st := c.planStep(n)
	for d, steps := range c.in.Mapping.Vertices {
		if !slices.Contains(steps, n) {
			continue
		}
		v := c.in.Trace.Vertices[d]
		if v == nil {
			continue
		}
		for _, in := range v.Inputs {
			for _, m := range c.in.Mapping.Vertices[in] {
				if m == n || !c.missed(m) || slices.Contains(same, m) || slices.Contains(other, m) {
					continue
				}
				if p := c.planStep(m); st != nil && p != nil && p.StageIndex == st.StageIndex {
					same = append(same, m)
				} else {
					other = append(other, m)
				}
			}
		}
	}
	return same, other
}

// origin follows missed inputs from step n up to the miss root they come
// from; n itself when none is found.
func (c *ruleCtx) origin(n int, seen map[int]bool) int {
	for !c.roots[n] && !seen[n] {
		seen[n] = true
		same, other := c.missedInputs(n)
		switch {
		case len(same) > 0:
			n = slices.Max(same)
		case len(other) > 0:
			n = slices.Max(other)
		default:
			return n
		}
	}
	return n
}
