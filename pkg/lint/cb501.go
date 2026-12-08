package lint

import (
	"encoding/json"
	"fmt"
	"path"

	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

// cb501 reports a missing ignore file when a COPY or ADD sends the whole
// build context, or a directory holding a likely-ignorable path (design §3,
// D12–D14).
type cb501 struct{}

func (cb501) Code() string { return "CB501" }

func (cb501) Check(in *Input) []report.Finding {
	if in.Ignore != nil {
		return nil
	}
	broad := firstBroadSource(in)
	if broad == nil {
		return nil
	}
	df := in.Dockerfile

	candidates := make([]string, 0, len(in.Candidates))
	for _, c := range in.Candidates {
		candidates = append(candidates, c.Path)
	}
	sev := report.SeverityNote
	if len(candidates) > 0 {
		sev = report.SeverityWarning
	}
	f := newFinding("CB501", sev, instrLocation(df, broad))
	f.Summary = fmt.Sprintf("no .dockerignore found; %s on line %d sends the whole build context",
		broad.Original, broad.Location.StartLine)

	lookedFor := in.IgnoreLookedFor
	if lookedFor == nil {
		lookedFor = []string{}
	}
	ev, err := json.Marshal(struct {
		LookedFor  []string `json:"lookedFor"`
		Candidates []string `json:"candidates"`
	}{lookedFor, candidates})
	if err != nil {
		panic(err) // cannot happen: string slices always encode
	}
	f.Evidence = ev

	file := path.Join(in.ContextDir, ".dockerignore")
	lines := candidates
	description := fmt.Sprintf("Create %s excluding %d path(s) found in the build context", file, len(lines))
	if !in.ContextReadable {
		lines = []string{".git"}
		description = fmt.Sprintf("Create %s excluding .git, a default because the build context could not be read", file)
	}
	if len(lines) == 0 {
		f.Fix = &report.Fix{
			Kind:        report.FixManual,
			Description: fmt.Sprintf("Create %s listing files the image does not need", file),
		}
	} else {
		f.Fix = &report.Fix{
			Kind:        report.FixDockerignoreAppend,
			Safe:        true,
			Description: description,
			File:        file,
			Lines:       lines,
			Edits:       []report.Edit{{File: file, Create: true, Replacement: lines}},
		}
	}
	return []report.Finding{f}
}

// firstBroadSource returns the first COPY or ADD, in file order, with a
// source that is the whole context or a directory holding a candidate.
func firstBroadSource(in *Input) *dockerfile.Instruction {
	for i := range in.Dockerfile.Stages {
		for _, src := range contextSources(&in.Dockerfile.Stages[i]) {
			if wholeContext(src.Path) || includesCandidate(src, in) {
				return src.Instr
			}
		}
	}
	return nil
}

func includesCandidate(src Source, in *Input) bool {
	for _, c := range in.Candidates {
		if ok, err := includes(src, c.Path); err == nil && ok {
			return true
		}
	}
	return false
}
