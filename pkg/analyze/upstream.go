package analyze

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/report"
	"github.com/omerozkilic/cacheblame/pkg/trace"
)

// roleUpstreamMiss is the role of the upstream stage's first miss in a
// CB101 cause.
const roleUpstreamMiss = "upstream-miss"

// Values of the CB101 evidence "via".
const (
	viaCopyFrom  = "copy-from"
	viaMountFrom = "mount-from"
)

// upstreamRule reports, for a miss root, the COPY --from and
// RUN --mount=from steps of other stages that missed because the root's
// stage produced different files (CB101, design §5.3).
type upstreamRule struct{}

// cb101Evidence is the evidence of CB101 (docs/codes/CB101.md).
type cb101Evidence struct {
	UpstreamStage string   `json:"upstreamStage"`
	Via           string   `json:"via"`
	UpstreamStep  int      `json:"upstreamStep,omitempty"`
	Sources       []string `json:"sources,omitempty"`
}

// Explain returns a CB101 for every step that
//   - the trace shows missed (a cached step read identical files),
//   - is not a miss root itself and not continuing a missed chain of its
//     own stage or of the stage it is built FROM (those are consequences),
//   - reads another stage with COPY --from or RUN --mount=from,
//   - has unchanged own inputs, and
//   - whose upstream stage's first miss comes from root.
func (upstreamRule) Explain(c *ruleCtx, root trace.Root, _ StepDiff) []report.Cause {
	var out []report.Cause
	for _, s := range c.in.Mapping.Steps {
		n := s.Step
		if n == root.Step || c.roots[n] || !c.missed(n) {
			continue
		}
		st := c.planStep(n)
		if st == nil || st.Instr == nil {
			continue
		}
		via, ref, sources := stageSource(st.Instr)
		if via == "" {
			continue
		}
		up := c.stageByRef(ref, st.StageIndex)
		if up < 0 || up == st.StageIndex || c.chainMissed(st) || ownInputsChanged(c.diffs[n]) {
			continue
		}
		first := c.firstMissIn(up)
		if first == 0 || c.origin(first, map[int]bool{}) != root.Step {
			continue
		}
		upStep := c.planStep(first)
		ev := cb101Evidence{UpstreamStage: upStep.StageName, Via: via, UpstreamStep: first, Sources: sources}

		cause := newCause("CB101", n, c.location(n))
		cause.Confidence = confidence(c, n)
		related := c.location(first)
		related.Role = roleUpstreamMiss
		cause.Related = []report.Location{related}
		cause.Evidence, _ = json.Marshal(ev)
		form := "COPY --from=" + ref
		if via == viaMountFrom {
			form = "RUN --mount=from=" + ref
		}
		cause.Summary = fmt.Sprintf("%s on line %d missed because stage %s produced different files after its miss at step %d",
			form, st.Location.StartLine, ev.UpstreamStage, first)
		out = append(out, cause)
	}
	return out
}

// ownInputsChanged reports whether a step's own recorded inputs differ from
// the baseline; such a step is explained by them, not by CB101.
func ownInputsChanged(d StepDiff) bool {
	return !d.Comparable || d.Instruction.Changed || len(d.Args) > 0 || d.BaseImage ||
		d.Selection != nil && len(d.Selection.Changes) > 0
}

// mountOption matches one --mount flag of a RUN instruction.
var mountOption = regexp.MustCompile(`--mount=(\S+)`)

// stageSource returns how an instruction reads another stage or image (via
// copy-from or mount-from), the reference as written and the sources as
// written: the COPY sources or the mount target.
func stageSource(in *dockerfile.Instruction) (via, ref string, sources []string) {
	if in.Copy != nil && in.Copy.From != "" {
		return viaCopyFrom, in.Copy.From, slices.Clone(in.Copy.Sources)
	}
	if in.Kind != "RUN" {
		return "", "", nil
	}
	for _, m := range mountOption.FindAllStringSubmatch(in.Original, -1) {
		var from, target string
		for opt := range strings.SplitSeq(m[1], ",") {
			k, v, _ := strings.Cut(opt, "=")
			v = strings.Trim(v, `"'`)
			switch strings.ToLower(k) {
			case "from":
				from = v
			case "target", "dst", "destination":
				target = v
			}
		}
		if from != "" {
			if target != "" {
				sources = []string{target}
			}
			return viaMountFrom, from, sources
		}
	}
	return "", "", nil
}

// stageByRef returns the built stage a --from reference in stage current
// names (by name or index), or -1 for an image, a named context or a stage
// that is not built.
func (c *ruleCtx) stageByRef(ref string, current int) int {
	if c.in.File == nil || c.in.Plan == nil {
		return -1
	}
	stages := c.in.File.Stages
	i := -1
	if n, err := strconv.Atoi(ref); err == nil {
		if n >= 0 && n < len(stages) {
			i = n
		}
	} else {
		i = slices.IndexFunc(stages, func(s dockerfile.Stage) bool { return s.Name != "" && strings.EqualFold(s.Name, ref) })
	}
	if i < 0 || i == current || !slices.Contains(c.in.Plan.Stages, i) {
		return -1
	}
	return i
}

// firstMissIn returns the first missed step of stage idx, 0 when none
// missed.
func (c *ruleCtx) firstMissIn(idx int) int {
	for _, st := range c.in.Plan.Steps {
		if st.StageIndex == idx && c.missed(st.Number) {
			return st.Number
		}
	}
	return 0
}

// chainMissed reports whether a step before st in its stage missed, or,
// for a stage built FROM another stage, any step of that stage's chain:
// st then re-ran as a consequence of that chain.
func (c *ruleCtx) chainMissed(st *dockerfile.Step) bool {
	for _, p := range c.in.Plan.Steps {
		if p.StageIndex == st.StageIndex && p.Number < st.Number && c.missed(p.Number) {
			return true
		}
	}
	seen := map[int]bool{st.StageIndex: true}
	for idx := st.StageIndex; ; {
		b := c.in.File.Stages[idx].Base
		if b.Kind != dockerfile.BaseStage || seen[b.StageIndex] {
			return false
		}
		idx = b.StageIndex
		seen[idx] = true
		if c.firstMissIn(idx) != 0 {
			return true
		}
	}
}
