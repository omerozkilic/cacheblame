package report

import "encoding/json"

// Severity is a finding's severity. It maps 1:1 to SARIF levels and to
// --fail-on severity thresholds. The set of severities is closed.
type Severity string

// Severities.
const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
	SeverityNote    Severity = "note"
)

// Rank orders severities: note 1, warning 2, error 3, and 0 for unknown
// values.
func (s Severity) Rank() int {
	switch s {
	case SeverityNote:
		return 1
	case SeverityWarning:
		return 2
	case SeverityError:
		return 3
	}
	return 0
}

// Confidence states how sure cacheblame is about a finding. The set of
// confidences is closed. Lint findings are always ConfidencePossible.
type Confidence string

// Confidences.
const (
	ConfidenceConfirmed Confidence = "confirmed"
	ConfidenceLikely    Confidence = "likely"
	ConfidencePossible  Confidence = "possible"
)

// Finding is one detected problem.
type Finding struct {
	Code       string     `json:"code"` // ^CB[0-9]{3}$
	Title      string     `json:"title"`
	Severity   Severity   `json:"severity"`
	Confidence Confidence `json:"confidence"`
	Summary    string     `json:"summary"`
	Location   Location   `json:"location"`
	Related    []Location `json:"related,omitempty"`
	// Evidence is the per-code evidence object, documented on each code page.
	// It never contains line numbers or build-arg/env values.
	Evidence json.RawMessage `json:"evidence,omitempty"`
	Fix      *Fix            `json:"fix,omitempty"`
	Docs     string          `json:"docs"`
}

// Location is a 1-based, inclusive line range in a file. File is relative
// and slash-separated. Role says how a related location relates to the
// finding (for example "invalidated-step").
type Location struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	EndLine int    `json:"endLine"`
	Role    string `json:"role,omitempty"`
}
