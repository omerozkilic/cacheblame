package lint

import (
	"encoding/json"
	"fmt"

	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

// cb010 reports likely-ignorable paths that exist in the build context, are
// not excluded by the ignore file and are copied by a COPY or ADD (design §3,
// D12, D15). Without an ignore file CB501 reports the candidates instead.
type cb010 struct{}

func (cb010) Code() string { return "CB010" }

func (cb010) Check(in *Input) []report.Finding {
	if in.Ignore == nil || !in.ContextReadable {
		return nil
	}
	ig := in.Ignore
	last := ig.LastLine()
	loc := report.Location{File: ig.File, Line: max(last, 1), EndLine: max(last, 1)}

	var out []report.Finding
	for _, c := range in.Candidates {
		src := firstIncludingSource(in, c.Path)
		if src == nil {
			continue
		}
		sev := report.SeverityNote
		if c.Class == buildcontext.ClassVCS || c.Class == buildcontext.ClassDependency {
			sev = report.SeverityWarning
		}
		f := newFinding("CB010", sev, loc)
		f.Summary = fmt.Sprintf("%s is part of the build context and not excluded by %s", c.Path, ig.File)
		rel := instrLocation(in.Dockerfile, src.Instr)
		rel.Role = "includes-path"
		f.Related = []report.Location{rel}

		ev, err := json.Marshal(struct {
			Path  string `json:"path"`
			Class string `json:"class"`
		}{c.Path, string(c.Class)})
		if err != nil {
			panic(err) // cannot happen: strings always encode
		}
		f.Evidence = ev

		edit := report.Edit{File: ig.File, Replacement: []string{c.Path}}
		if last >= 1 {
			edit = report.Edit{
				File: ig.File, StartLine: last, EndLine: last,
				Replacement: []string{ig.Lines[last-1], c.Path},
			}
		}
		f.Fix = &report.Fix{
			Kind:        report.FixDockerignoreAppend,
			Safe:        true,
			Description: fmt.Sprintf("Add %q to %s", c.Path, ig.File),
			File:        ig.File,
			Lines:       []string{c.Path},
			Edits:       []report.Edit{edit},
		}
		out = append(out, f)
	}
	return out
}

// firstIncludingSource returns the first context source, in file order, that
// includes the context path p, or nil.
func firstIncludingSource(in *Input, p string) *Source {
	for i := range in.Dockerfile.Stages {
		for _, src := range contextSources(&in.Dockerfile.Stages[i]) {
			if ok, err := includes(src, p); err == nil && ok {
				return &src
			}
		}
	}
	return nil
}
