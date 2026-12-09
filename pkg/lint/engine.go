package lint

import (
	"context"
	"errors"
	"io/fs"
	"regexp"

	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

// Input is what the lint rules analyse.
type Input struct {
	Dockerfile      *dockerfile.File
	ContextDir      string               // display path, slash-separated, e.g. "."
	Context         fs.FS                // nil when the context cannot be read
	Ignore          *buildcontext.Ignore // nil when no ignore file exists
	IgnoreLookedFor []string             // buildcontext.IgnoreFileCandidates result

	// Filled by Run before rules execute:
	Candidates      []buildcontext.Candidate
	ContextReadable bool
}

// Options configures Run.
type Options struct {
	Tool report.Tool
}

// Rule is one lint rule. Check returns the rule's findings for in; it must
// not modify in.
type Rule interface {
	Code() string
	Check(in *Input) []report.Finding
}

// rules are run in order. Each new rule appends one entry.
var rules = []Rule{
	cb501{},
	cb502{},
	cb500{},
	cb503{},
	cb010{},
}

// knownFrontend matches syntax directives that select the official
// Dockerfile frontend, whose parser cacheblame embeds: a 1.x tag, a 1.x tag
// with a digest, or a digest alone, optionally prefixed with docker.io/.
var knownFrontend = regexp.MustCompile(`^(docker\.io/)?docker/dockerfile(:1(\.[0-9]+){0,2}(@sha256:[a-f0-9]{64})?|@sha256:[a-f0-9]{64})$`)

// Run lints in and returns the finalized "lint" report. It returns ctx.Err()
// when ctx is cancelled before a rule runs.
func Run(ctx context.Context, in Input, opt Options) (*report.Report, error) {
	if in.Dockerfile == nil {
		return nil, errors.New("lint: no Dockerfile")
	}
	df := in.Dockerfile
	r := report.New("lint", opt.Tool)
	r.Inputs = report.Inputs{Context: in.ContextDir, Dockerfile: df.Path}
	if in.Ignore != nil {
		r.Inputs.IgnoreFile = in.Ignore.File
	}
	if df.Syntax != nil {
		r.Inputs.Syntax = df.Syntax.Value
		if !knownFrontend.MatchString(df.Syntax.Value) {
			r.Notices = append(r.Notices, report.Notice{
				Kind: report.NoticeCustomFrontend,
				Message: "syntax directive selects " + df.Syntax.Value +
					"; parsing may differ from cacheblame's BuildKit v0.35.1 parser",
				Location: rangeLocation(df.Path, df.Syntax.Location),
			})
		}
	}
	for _, w := range df.Warnings {
		r.Notices = append(r.Notices, report.Notice{
			Kind:     report.NoticeParserWarning,
			Message:  w.Message,
			Location: rangeLocation(df.Path, w.Location),
		})
	}

	in.Candidates, in.ContextReadable = nil, false
	if in.Context != nil {
		cands, err := buildcontext.FindCandidates(in.Context, in.Ignore)
		if err == nil {
			in.Candidates, in.ContextReadable = cands, true
		}
	}
	if !in.ContextReadable {
		r.Notices = append(r.Notices, report.Notice{
			Kind:    report.NoticeContextUnreadable,
			Message: `build context "` + in.ContextDir + `" could not be read; CB010 skipped`,
		})
	}

	for _, rule := range rules {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r.Findings = append(r.Findings, rule.Check(&in)...)
	}
	r.Finalize()
	return r, nil
}

func rangeLocation(file string, rg dockerfile.Range) *report.Location {
	return &report.Location{File: file, Line: rg.StartLine, EndLine: rg.EndLine}
}
