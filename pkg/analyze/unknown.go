package analyze

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/omerozkilic/cacheblame/pkg/report"
	"github.com/omerozkilic/cacheblame/pkg/trace"
)

// Values of the CB900 evidence "reason" and "inputs".
const (
	reasonNoInputChange   = "no-input-change"
	reasonUnmodelledInput = "unmodelled-input"

	inputBuildArg      = "build-arg"
	inputBaseImage     = "base-image"
	inputNamedContext  = "named-context"
	inputNotComparable = "not-comparable"
)

// unknownRule is the fallback for a miss root no other rule explained
// (CB900, design §5.4).
type unknownRule struct{}

// cb900Evidence is the evidence of CB900 (docs/codes/CB900.md): kinds of
// inputs only, never values or digests.
type cb900Evidence struct {
	Reason string   `json:"reason"`
	Inputs []string `json:"inputs,omitempty"`
}

// Explain reports CB900 at the root: no-input-change when its diff is
// empty, else unmodelled-input naming the kinds of inputs that differ and
// are not explained in v0.2. Its confidence is always possible.
func (unknownRule) Explain(c *ruleCtx, root trace.Root, d StepDiff) []report.Cause {
	loc := c.location(root.Step)
	cause := newCause("CB900", root.Step, loc)
	ev := cb900Evidence{Reason: reasonUnmodelledInput, Inputs: unmodelledInputs(d)}
	head := fmt.Sprintf("%s on line %d missed", c.stepKeyword(root.Step), loc.Line)
	switch {
	case len(ev.Inputs) > 0:
		cause.Summary = head + "; the inputs that changed since the baseline are not explained yet: " +
			strings.Join(ev.Inputs, ", ")
	case d.Instruction.Changed || d.Selection != nil && len(d.Selection.Changes) > 0:
		// A recorded change no other rule claimed.
		cause.Summary = head + "; its recorded inputs changed since the baseline in a way cacheblame does not explain"
	default:
		ev.Reason = reasonNoInputChange
		cause.Summary = head + " although every input cacheblame records is unchanged since the baseline; " +
			"the build cache may have been pruned or the builder recreated"
	}
	cause.Evidence, _ = json.Marshal(ev)
	return []report.Cause{cause}
}

// unmodelledInputs returns the kinds of inputs of a step diff that differ
// but are not modelled in v0.2, sorted.
func unmodelledInputs(d StepDiff) []string {
	if !d.Comparable {
		return []string{inputNotComparable}
	}
	var kinds []string
	if len(d.Args) > 0 {
		kinds = append(kinds, inputBuildArg)
	}
	if d.BaseImage {
		kinds = append(kinds, inputBaseImage)
	}
	if d.NamedContext {
		kinds = append(kinds, inputNamedContext)
	}
	if d.Selection != nil && !d.Selection.Comparable {
		kinds = append(kinds, inputNotComparable)
	}
	sort.Strings(kinds)
	return kinds
}
