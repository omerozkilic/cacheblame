package trace

import (
	"fmt"
	"strings"
	"time"
)

// Trace sources.
const (
	SourceRawJSON = "rawjson" // live `docker buildx build --progress=rawjson`
	SourceHistory = "history" // `docker buildx history logs --progress=rawjson`
)

// Vertex is one BuildKit vertex with every update for its digest merged.
//
// The vertex name and error message are unexported and kept in memory only:
// names contain expanded build-arg values. String, GoString and Format print
// the digest only.
type Vertex struct {
	Digest    string
	Inputs    []string   // digests of input vertices
	Started   *time.Time // earliest start reported
	Completed *time.Time // latest completion reported
	Cached    bool       // any update reported the vertex as cached
	Failed    bool       // an error was reported
	Canceled  bool       // the error contains "context canceled"
	name      string
	errMsg    string
}

// Name returns the vertex name, such as "[base 2/4] WORKDIR /app". It is used
// to map vertices to Dockerfile steps and by the progress renderer, and must
// never be persisted or printed outside the re-rendered progress.
func (v *Vertex) Name() string { return v.name }

// ErrorMessage returns the error message BuildKit reported for the vertex.
// Like the name, it stays in memory.
func (v *Vertex) ErrorMessage() string { return v.errMsg }

// String returns the digest only.
func (v Vertex) String() string { return v.Digest }

// GoString returns the digest only.
func (v Vertex) GoString() string { return v.Digest }

// Format implements fmt.Formatter so that every verb, including %+v and %#v,
// prints the digest only.
func (v Vertex) Format(s fmt.State, _ rune) { _, _ = fmt.Fprint(s, v.Digest) }

// Status is one progress status of a vertex, such as a transfer counter. Its
// id and name are kept in memory only.
type Status struct {
	Vertex    string // vertex digest
	Current   int64
	Total     int64
	Timestamp *time.Time
	Started   *time.Time
	Completed *time.Time
	id, name  string
}

// ID returns the status id.
func (s Status) ID() string { return s.id }

// Name returns the status name.
func (s Status) Name() string { return s.name }

// String returns the vertex digest only.
func (s Status) String() string { return "status of " + s.Vertex }

// GoString returns the vertex digest only.
func (s Status) GoString() string { return s.String() }

// Format prints the vertex digest only, for every verb.
func (s Status) Format(f fmt.State, _ rune) { _, _ = fmt.Fprint(f, s.String()) }

// Log is one chunk of a vertex's output. Data is kept in memory only.
type Log struct {
	Vertex    string // vertex digest
	Stream    int    // 1 stdout, 2 stderr
	Timestamp *time.Time
	Data      []byte
}

// String returns the vertex digest and the data size only.
func (l Log) String() string { return fmt.Sprintf("log of %s (%d bytes)", l.Vertex, len(l.Data)) }

// GoString returns the vertex digest and the data size only.
func (l Log) GoString() string { return l.String() }

// Format prints the vertex digest and the data size only, for every verb.
func (l Log) Format(f fmt.State, _ rune) { _, _ = fmt.Fprint(f, l.String()) }

// Event is what one input line produced: the merged vertices it updated, its
// statuses and logs, or, for a non-JSON line, the line as a warning.
type Event struct {
	Vertexes []*Vertex
	Statuses []Status
	Logs     []Log
	Warning  string // a non-JSON line, such as "WARNING: …" or an error code frame; in memory only
}

// String lists the vertex digests and counts only.
func (e Event) String() string {
	d := make([]string, len(e.Vertexes))
	for i, v := range e.Vertexes {
		d[i] = v.Digest
	}
	return fmt.Sprintf("Event{Vertexes: [%s], Statuses: %d, Logs: %d, Warning: %t}",
		strings.Join(d, " "), len(e.Statuses), len(e.Logs), e.Warning != "")
}

// GoString lists the vertex digests and counts only.
func (e Event) GoString() string { return e.String() }

// Format lists the vertex digests and counts only, for every verb.
func (e Event) Format(f fmt.State, _ rune) { _, _ = fmt.Fprint(f, e.String()) }

// BuildTrace is the merged view of one build's progress stream.
type BuildTrace struct {
	Source             string             // SourceRawJSON or SourceHistory
	Vertices           map[string]*Vertex // merged by digest
	Order              []string           // digests in first-seen order
	Warnings           []string           // non-JSON lines, in memory only
	Started, Completed *time.Time         // earliest start of an uncached vertex (of any if all cached), latest vertex completion
}

// String prints the source and counts only.
func (t BuildTrace) String() string {
	return fmt.Sprintf("BuildTrace{Source: %s, Vertices: %d, Warnings: %d}", t.Source, len(t.Order), len(t.Warnings))
}

// GoString prints the source and counts only.
func (t BuildTrace) GoString() string { return t.String() }

// Format prints the source and counts only, for every verb.
func (t BuildTrace) Format(f fmt.State, _ rune) { _, _ = fmt.Fprint(f, t.String()) }

// StepStatus is the normalized, persistable state of one Dockerfile step
// (design §2.4). It holds no names, messages or values. Mapping vertices to
// steps fills it.
type StepStatus struct {
	Step       int // cacheblame step number (ARCHITECTURE §6)
	Cached     bool
	Failed     bool
	NotRun     bool
	StartedAt  *time.Time
	DurationMs int64
	Method     string // "provenance" or "name"
}
