package report

import (
	"cmp"
	"slices"
)

// Identification of the report contract (ADR-0013).
const (
	Kind          = "cacheblame.report"
	SchemaVersion = 1
	SchemaID      = "https://omerozkilic.github.io/cacheblame/schema/report-v1.json"
)

// Status is the overall outcome of a command. It is an open string: consumers
// must accept values they do not know.
type Status string

// Known statuses. StatusClean and StatusFindings belong to lint;
// StatusHit, StatusMiss and StatusBuildFailed to build and explain.
const (
	StatusClean       Status = "clean"
	StatusFindings    Status = "findings"
	StatusHit         Status = "hit"
	StatusMiss        Status = "miss"
	StatusBuildFailed Status = "build-failed"
)

// ModeSimple is the detection tier of build and explain in v0.2. Mode is an
// open string; lint reports have no mode.
const ModeSimple = "simple"

// Known notice kinds. Notice kinds are open strings.
const (
	NoticeCustomFrontend           = "custom-frontend"
	NoticeParserWarning            = "parser-warning"
	NoticeContextUnreadable        = "context-unreadable"
	NoticeNoBaseline               = "no-baseline"
	NoticeBaselineNotTied          = "baseline-not-tied"
	NoticeCacheDisabled            = "cache-disabled"
	NoticeUnsupportedContext       = "unsupported-context"
	NoticeStoreRecordSkipped       = "store-record-skipped"
	NoticeAnalysisIncomplete       = "analysis-incomplete"
	NoticeContextChangedSinceBuild = "context-changed-since-build"
)

// Report is one cacheblame report. Mode, Build, Baseline, Trace, FirstMiss,
// FailedStep, Causes, Consequences and EstimatedLoss belong to build and explain; they
// are absent from lint reports, so lint output is unchanged.
type Report struct {
	Kind          string        `json:"kind"`
	SchemaVersion int           `json:"schemaVersion"`
	Tool          Tool          `json:"tool"`
	Command       string        `json:"command"`
	Status        Status        `json:"status"`
	Mode          string        `json:"mode,omitempty"`
	Inputs        Inputs        `json:"inputs"`
	Build         *Build        `json:"build,omitempty"`
	Baseline      *Baseline     `json:"baseline,omitempty"`
	Trace         *TraceSummary `json:"trace,omitempty"`
	FirstMiss     *StepRef      `json:"firstMiss,omitempty"`
	// FailedStep is the step whose command failed. It is set only when the
	// status is build-failed and the failing step is known; it can come after
	// FirstMiss.
	FailedStep *StepRef `json:"failedStep,omitempty"`
	Summary    Summary  `json:"summary"`
	// Causes is nil for lint (absent) and non-nil for build and explain, so
	// that an empty list encodes as [].
	Causes        []Cause       `json:"causes,omitzero"`
	Consequences  *Consequences `json:"consequences,omitempty"`
	EstimatedLoss *Loss         `json:"estimatedLoss,omitempty"`
	Findings      []Finding     `json:"findings"`
	Notices       []Notice      `json:"notices"`
}

// Tool identifies the program that produced the report.
type Tool struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Inputs describes what the command analysed. Paths are relative and
// slash-separated.
type Inputs struct {
	Context    string `json:"context"`
	Dockerfile string `json:"dockerfile"`
	IgnoreFile string `json:"ignoreFile,omitempty"`
	Syntax     string `json:"syntax,omitempty"`
	// Target is the build target stage as given; empty for the last stage.
	Target string `json:"target,omitempty"`
	// Platform is the normalized target platform, for example linux/amd64.
	Platform string `json:"platform,omitempty"`
	// BuildArgs holds the sorted names of the build arguments set for the
	// build. Never values.
	BuildArgs []string `json:"buildArgs,omitempty"`
}

// Summary counts the findings and, for build and explain, the causes.
// BySeverity counts findings only.
type Summary struct {
	Findings         int             `json:"findings"`
	BySeverity       SeverityCounts  `json:"bySeverity"`
	Causes           *int            `json:"causes,omitempty"`
	CausesBySeverity *SeverityCounts `json:"causesBySeverity,omitempty"`
}

// SeverityCounts counts findings per severity.
type SeverityCounts struct {
	Error   int `json:"error"`
	Warning int `json:"warning"`
	Note    int `json:"note"`
}

// Notice is a tool message that is not a finding. Notices have no code and
// never affect the exit status.
type Notice struct {
	Kind     string    `json:"kind"`
	Message  string    `json:"message"`
	Location *Location `json:"location,omitempty"`
}

// New returns an empty report for command: Kind and SchemaVersion are set,
// and Findings and Notices are non-nil so that they encode as [].
func New(command string, tool Tool) *Report {
	return &Report{
		Kind:          Kind,
		SchemaVersion: SchemaVersion,
		Tool:          tool,
		Command:       command,
		Findings:      []Finding{},
		Notices:       []Notice{},
	}
}

// Finalize sorts the findings and fills Summary.
//
// Without a Mode (lint) it sets Status to StatusClean or StatusFindings.
// With a Mode (build and explain) it also sorts the causes, makes Causes
// non-nil, counts them in Summary and leaves Status as the caller set it.
func (r *Report) Finalize() {
	if r.Findings == nil {
		r.Findings = []Finding{}
	}
	if r.Notices == nil {
		r.Notices = []Notice{}
	}
	SortFindings(r.Findings)
	r.Summary = Summary{Findings: len(r.Findings)}
	for _, f := range r.Findings {
		r.Summary.BySeverity.add(f.Severity)
	}
	if r.Mode != "" {
		if r.Causes == nil {
			r.Causes = []Cause{}
		}
		SortCauses(r.Causes)
		n := len(r.Causes)
		var counts SeverityCounts
		for _, c := range r.Causes {
			counts.add(c.Severity)
		}
		r.Summary.Causes = &n
		r.Summary.CausesBySeverity = &counts
		return
	}
	r.Status = StatusFindings
	if len(r.Findings) == 0 {
		r.Status = StatusClean
	}
}

func (c *SeverityCounts) add(s Severity) {
	switch s {
	case SeverityError:
		c.Error++
	case SeverityWarning:
		c.Warning++
	case SeverityNote:
		c.Note++
	}
}

// SortFindings sorts findings by location file, location line, code and
// summary.
func SortFindings(fs []Finding) {
	slices.SortStableFunc(fs, func(a, b Finding) int {
		return cmp.Or(
			cmp.Compare(a.Location.File, b.Location.File),
			cmp.Compare(a.Location.Line, b.Location.Line),
			cmp.Compare(a.Code, b.Code),
			cmp.Compare(a.Summary, b.Summary),
		)
	})
}
