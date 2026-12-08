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

// Known statuses. StatusMiss and StatusBuildFailed are reserved for the
// build and explain commands.
const (
	StatusClean       Status = "clean"
	StatusFindings    Status = "findings"
	StatusMiss        Status = "miss"
	StatusBuildFailed Status = "build-failed"
)

// Known notice kinds. Notice kinds are open strings.
const (
	NoticeCustomFrontend    = "custom-frontend"
	NoticeParserWarning     = "parser-warning"
	NoticeContextUnreadable = "context-unreadable"
)

// Report is one cacheblame report.
type Report struct {
	Kind          string    `json:"kind"`
	SchemaVersion int       `json:"schemaVersion"`
	Tool          Tool      `json:"tool"`
	Command       string    `json:"command"`
	Status        Status    `json:"status"`
	Inputs        Inputs    `json:"inputs"`
	Summary       Summary   `json:"summary"`
	Findings      []Finding `json:"findings"`
	Notices       []Notice  `json:"notices"`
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
}

// Summary counts the findings.
type Summary struct {
	Findings   int            `json:"findings"`
	BySeverity SeverityCounts `json:"bySeverity"`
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

// Finalize sorts the findings, fills Summary and sets Status to StatusClean
// or StatusFindings.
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
		switch f.Severity {
		case SeverityError:
			r.Summary.BySeverity.Error++
		case SeverityWarning:
			r.Summary.BySeverity.Warning++
		case SeverityNote:
			r.Summary.BySeverity.Note++
		}
	}
	r.Status = StatusFindings
	if len(r.Findings) == 0 {
		r.Status = StatusClean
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
