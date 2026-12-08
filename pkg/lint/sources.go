package lint

import (
	"fmt"
	"path"
	"strings"

	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/codes"
	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

// Source is one build-context source of a COPY or ADD instruction.
type Source struct {
	Stage *dockerfile.Stage
	Instr *dockerfile.Instruction
	Path  string // as written
}

// contextSources returns the sources of st's COPY and ADD instructions that
// read from the build context: instructions with --from, URL and git
// sources, and heredocs are left out.
func contextSources(st *dockerfile.Stage) []Source {
	var out []Source
	for i := range st.Instructions {
		in := &st.Instructions[i]
		if in.Copy == nil || in.Copy.From != "" {
			continue
		}
		for _, p := range in.Copy.Sources {
			if remoteSource(p) {
				continue
			}
			out = append(out, Source{Stage: st, Instr: in, Path: p})
		}
	}
	return out
}

// remoteSource reports whether an ADD source is a URL or a git reference.
func remoteSource(p string) bool {
	return strings.Contains(p, "://") || strings.HasPrefix(p, "git@")
}

// wholeContext reports whether the source copies the whole build context.
func wholeContext(src string) bool {
	switch src {
	case ".", "./", "*", "./*":
		return true
	}
	return false
}

// includes reports whether src copies the context path p: src is the whole
// context, or src names p or a directory above it, and the COPY's --exclude
// patterns do not exclude p. Sources containing "$" never include anything,
// because their value is not known statically.
func includes(src Source, p string) (bool, error) {
	if strings.Contains(src.Path, "$") {
		return false, nil
	}
	rel := p
	if !wholeContext(src.Path) {
		dir := path.Clean("/" + src.Path)[1:]
		switch {
		case dir == "" || dir == ".":
			// "/" or an equivalent spelling of the context root.
		case p == dir:
			return true, nil
		case strings.HasPrefix(p, dir+"/"):
			rel = strings.TrimPrefix(p, dir+"/")
		default:
			return false, nil
		}
	}
	if len(src.Instr.Copy.Excludes) == 0 {
		return true, nil
	}
	excluded, err := buildcontext.Excludes(src.Instr.Copy.Excludes, rel)
	if err != nil {
		return false, err
	}
	return !excluded, nil
}

// newFinding returns a finding of the registered code with its title, docs
// URL and confidence "possible". It panics for an unregistered code, which
// is a programming error.
func newFinding(code string, sev report.Severity, loc report.Location) report.Finding {
	c, ok := codes.Lookup(code)
	if !ok {
		panic(fmt.Sprintf("lint: code %s is not registered", code))
	}
	return report.Finding{
		Code:       c.ID,
		Title:      c.Title,
		Severity:   sev,
		Confidence: report.ConfidencePossible,
		Location:   loc,
		Docs:       c.DocsURL(),
	}
}

// instrLocation returns the location of the instruction in f.
func instrLocation(f *dockerfile.File, in *dockerfile.Instruction) report.Location {
	return *rangeLocation(f.Path, in.Location)
}

// sourceLines returns a copy of the source lines of rg.
func sourceLines(df *dockerfile.File, rg dockerfile.Range) []string {
	return append([]string(nil), df.Lines[rg.StartLine-1:rg.EndLine]...)
}
