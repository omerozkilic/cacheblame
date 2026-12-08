// Package render turns reports into text, JSON and SARIF. It never inspects the terminal.
package render

// Options are decided by the caller (internal/cli).
type Options struct {
	Color       bool                // text only
	SourceLines map[string][]string // SARIF only: report file path → source lines
}
