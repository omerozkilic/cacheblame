package lint

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

// volatileArgs are the build-argument names, compared case-insensitively,
// whose value usually changes on every build (design §3, D6). The list is
// deliberately narrow: *_VERSION names are not included.
var volatileArgs = []string{
	"GIT_COMMIT", "COMMIT", "COMMIT_SHA", "GIT_SHA", "SHA", "REVISION", "VCS_REF",
	"SOURCE_COMMIT", "BUILD_DATE", "BUILD_TIME", "BUILD_TIMESTAMP", "TIMESTAMP",
	"BUILD_ID", "BUILD_NUMBER", "BUILD_URL", "CI_PIPELINE_ID", "GITHUB_SHA",
	"GITHUB_RUN_ID", "GITHUB_RUN_NUMBER", "CACHEBUST", "CACHE_BUST",
}

// cb503 reports a volatile ARG declared in a stage before RUN instructions
// that do not reference it (design §3).
type cb503 struct{}

func (cb503) Code() string { return "CB503" }

func (cb503) Check(in *Input) []report.Finding {
	var out []report.Finding
	df := in.Dockerfile
	for si := range df.Stages {
		st := &df.Stages[si]
		for ii := range st.Instructions {
			decl := &st.Instructions[ii]
			if decl.Kind != "ARG" {
				continue
			}
			for _, a := range decl.Args {
				if !volatile(a.Name) {
					continue
				}
				if f, ok := cb503Finding(df, decl, a, st.Instructions[ii+1:]); ok {
					out = append(out, f)
				}
			}
		}
	}
	return out
}

func volatile(name string) bool {
	for _, v := range volatileArgs {
		if strings.EqualFold(name, v) {
			return true
		}
	}
	return false
}

func cb503Finding(df *dockerfile.File, decl *dockerfile.Instruction, a dockerfile.Arg, later []dockerfile.Instruction) (report.Finding, bool) {
	ref := argReference(a.Name)
	var affected []*dockerfile.Instruction
	var target *dockerfile.Instruction
	for i := range later {
		in := &later[i]
		if references(in, ref) {
			target = in
			break
		}
		if in.Kind == "RUN" {
			affected = append(affected, in)
		}
	}
	if len(affected) == 0 {
		return report.Finding{}, false
	}
	if target == nil {
		target = affected[len(affected)-1]
	}

	f := newFinding("CB503", report.SeverityWarning, instrLocation(df, decl))
	f.Summary = fmt.Sprintf("ARG %s on line %d is declared before %d RUN instruction(s) that do not reference it; they rerun whenever its value changes",
		a.Name, decl.Location.StartLine, len(affected))
	for _, r := range affected {
		loc := instrLocation(df, r)
		loc.Role = "invalidated-step"
		f.Related = append(f.Related, loc)
	}
	ev, err := json.Marshal(struct {
		Arg          string `json:"arg"`
		AffectedRuns int    `json:"affectedRuns"`
	}{a.Name, len(affected)})
	if err != nil {
		panic(err) // cannot happen: a string and an int always encode
	}
	f.Evidence = ev

	description := fmt.Sprintf("Move ARG %s to just before line %d", a.Name, target.Location.StartLine)
	if len(decl.Args) != 1 || a.HasDefault {
		// Copying the ARG lines could print a default value (D8).
		f.Fix = &report.Fix{Kind: report.FixManual, Description: description}
		return f, true
	}
	moved := append(sourceLines(df, decl.Location), sourceLines(df, target.Location)...)
	f.Fix = &report.Fix{
		Kind:        report.FixMoveArgLater,
		Description: description,
		Edits: []report.Edit{
			{File: df.Path, StartLine: decl.Location.StartLine, EndLine: decl.Location.EndLine, Replacement: []string{}},
			{File: df.Path, StartLine: target.Location.StartLine, EndLine: target.Location.EndLine, Replacement: moved},
		},
	}
	return f, true
}

// argReference matches $NAME (followed by a non-word character or the end)
// or ${NAME followed by "}" or a modifier, with the declared case.
func argReference(name string) *regexp.Regexp {
	q := regexp.QuoteMeta(name)
	return regexp.MustCompile(`\$(` + q + `(?:[^A-Za-z0-9_]|$)|\{` + q + `[}:\-+?#%/])`)
}

// references reports whether the instruction's text mentions the argument.
func references(in *dockerfile.Instruction, ref *regexp.Regexp) bool {
	if ref.MatchString(in.Original) {
		return true
	}
	if in.Run != nil {
		for _, h := range in.Run.Heredocs {
			if ref.MatchString(h) {
				return true
			}
		}
	}
	return false
}

// sourceLines returns a copy of the source lines of rg.
func sourceLines(df *dockerfile.File, rg dockerfile.Range) []string {
	return append([]string(nil), df.Lines[rg.StartLine-1:rg.EndLine]...)
}
