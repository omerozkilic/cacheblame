package analyze

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/omerozkilic/cacheblame/pkg/report"
	"github.com/omerozkilic/cacheblame/pkg/trace"
)

// roleInvalidatedStep is the role of the missed step in a CB100 cause
// located at another instruction.
const roleInvalidatedStep = "invalidated-step"

// instructionRule explains a miss root whose stage changed in the
// Dockerfile up to and including the root (CB100, design §5.2).
type instructionRule struct{}

// cb100Evidence is the evidence of CB100 (docs/codes/CB100.md). Before and
// After are masked display forms; Keys are variable names only.
type cb100Evidence struct {
	Instruction string   `json:"instruction"`
	Change      string   `json:"change"`
	Before      string   `json:"before,omitempty"`
	After       string   `json:"after,omitempty"`
	Keys        []string `json:"keys,omitempty"`
}

// Explain reports CB100 at the changed instruction when the root's diff
// has an instruction change; step is the root and, when the changed
// instruction is another one, related points at the root.
func (instructionRule) Explain(c *ruleCtx, root trace.Root, d StepDiff) []report.Cause {
	ch := d.Instruction
	if !d.Comparable || !ch.Changed {
		return nil
	}
	missed := c.location(root.Step)
	at := missed
	if ch.BeforeLine > 0 && ch.BeforeLine != missed.Line {
		at = c.lineLocation(ch.BeforeLine)
	}
	cause := newCause("CB100", root.Step, at)
	cause.Confidence = confidence(c, root.Step)
	if at.Line != missed.Line {
		missed.Role = roleInvalidatedStep
		cause.Related = []report.Location{missed}
	}

	ev := cb100Evidence{Instruction: keywordOf(ch.After), Change: ch.Change, Before: ch.Before, After: ch.After}
	if ch.Change == ChangeRemoved {
		ev.Instruction = keywordOf(ch.Before)
	}
	if ch.Change == ChangeValue {
		ev.Keys = ch.Keys
	}
	cause.Evidence, _ = json.Marshal(ev)
	cause.Summary = instructionSummary(c.stepKeyword(root.Step), missed.Line, ev, at.Line)
	return []report.Cause{cause}
}

// instructionSummary describes a CB100 cause: the missed step's keyword
// and line, the change and the changed instruction's line.
func instructionSummary(kw string, line int, ev cb100Evidence, at int) string {
	head := fmt.Sprintf("%s on line %d missed because ", kw, line)
	other := at != line
	switch ev.Change {
	case ChangeValue:
		if other {
			return head + fmt.Sprintf("the value of %s set by %s on line %d changed since the baseline",
				strings.Join(ev.Keys, ", "), ev.Instruction, at)
		}
		return head + fmt.Sprintf("the value of %s changed since the baseline", strings.Join(ev.Keys, ", "))
	case ChangeInserted:
		if other {
			return head + fmt.Sprintf("%s on line %d was inserted before it since the baseline", ev.Instruction, at)
		}
		return head + "the instruction was inserted since the baseline"
	case ChangeRemoved:
		return head + fmt.Sprintf("a %s instruction before it was removed since the baseline", ev.Instruction)
	}
	if other {
		return head + fmt.Sprintf("%s on line %d changed since the baseline", ev.Instruction, at)
	}
	return head + "the instruction changed since the baseline"
}

// keywordOf returns the upper-cased keyword of a display form.
func keywordOf(display string) string {
	kw, _, _ := strings.Cut(strings.TrimSpace(display), " ")
	return strings.ToUpper(kw)
}

// stepKeyword returns the keyword of plan step n, FROM for a FROM step.
func (c *ruleCtx) stepKeyword(n int) string {
	if st := c.planStep(n); st != nil && st.Instr != nil {
		return st.Instr.Kind
	}
	return "FROM"
}

// lineLocation returns the location of the instruction that starts at line,
// with its end line when a step of the plan starts there.
func (c *ruleCtx) lineLocation(line int) report.Location {
	loc := report.Location{File: c.in.Inputs.Dockerfile, Line: line, EndLine: line}
	if c.in.Plan != nil {
		for _, st := range c.in.Plan.Steps {
			if st.Location.StartLine == line {
				loc.EndLine = st.Location.EndLine
				break
			}
		}
	}
	return loc
}
