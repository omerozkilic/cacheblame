package trace

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

// maxLineBytes bounds one input line. A history log replay is a single line,
// so the limit is generous.
const maxLineBytes = 4 << 20

// wireLine is one rawjson line (BuildKit's SolveStatus). Unknown fields are
// ignored.
type wireLine struct {
	Vertexes []wireVertex `json:"vertexes"`
	Statuses []wireStatus `json:"statuses"`
	Logs     []wireLog    `json:"logs"`
}

type wireVertex struct {
	Digest    string     `json:"digest"`
	Inputs    []string   `json:"inputs"`
	Name      string     `json:"name"`
	Started   *time.Time `json:"started"`
	Completed *time.Time `json:"completed"`
	Cached    bool       `json:"cached"`
	Error     string     `json:"error"`
}

type wireStatus struct {
	ID        string     `json:"id"`
	Vertex    string     `json:"vertex"`
	Name      string     `json:"name"`
	Total     int64      `json:"total"`
	Current   int64      `json:"current"`
	Timestamp *time.Time `json:"timestamp"`
	Started   *time.Time `json:"started"`
	Completed *time.Time `json:"completed"`
}

type wireLog struct {
	Vertex    string     `json:"vertex"`
	Stream    int        `json:"stream"`
	Data      []byte     `json:"data"`
	Timestamp *time.Time `json:"timestamp"`
}

// Parser merges rawjson lines into a BuildTrace. It is not safe for
// concurrent use.
type Parser struct {
	source   string
	vertices map[string]*Vertex
	order    []string
	warnings []string
}

// NewParser returns a parser for a stream from source (SourceRawJSON or
// SourceHistory).
func NewParser(source string) *Parser {
	return &Parser{source: source, vertices: map[string]*Vertex{}}
}

// Line consumes one line. A JSON object is merged into the trace and returned
// as an event whose Vertexes are the merged vertices it updated. Any other
// non-blank line (an error code frame, "ERROR: …", "WARNING: …") becomes
// Event.Warning and is recorded in the trace's warnings. Blank lines yield an
// empty event.
func (p *Parser) Line(line []byte) Event {
	text := bytes.TrimRight(line, "\r\n")
	trimmed := bytes.TrimSpace(text)
	if len(trimmed) == 0 {
		return Event{}
	}
	var w wireLine
	if trimmed[0] != '{' || json.Unmarshal(trimmed, &w) != nil {
		s := string(text)
		p.warnings = append(p.warnings, s)
		return Event{Warning: s}
	}

	var ev Event
	for _, wv := range w.Vertexes {
		if wv.Digest == "" {
			continue
		}
		ev.Vertexes = append(ev.Vertexes, p.merge(wv))
	}
	for _, ws := range w.Statuses {
		ev.Statuses = append(ev.Statuses, Status{
			Vertex: ws.Vertex, Current: ws.Current, Total: ws.Total,
			Timestamp: ws.Timestamp, Started: ws.Started, Completed: ws.Completed,
			id: ws.ID, name: ws.Name,
		})
	}
	for _, wl := range w.Logs {
		ev.Logs = append(ev.Logs, Log{Vertex: wl.Vertex, Stream: wl.Stream, Timestamp: wl.Timestamp, Data: wl.Data})
	}
	return ev
}

func (p *Parser) merge(wv wireVertex) *Vertex {
	v, ok := p.vertices[wv.Digest]
	if !ok {
		v = &Vertex{Digest: wv.Digest}
		p.vertices[wv.Digest] = v
		p.order = append(p.order, wv.Digest)
	}
	if wv.Name != "" {
		v.name = wv.Name
	}
	if len(wv.Inputs) > 0 {
		v.Inputs = append([]string(nil), wv.Inputs...)
	}
	v.Started = earliest(v.Started, wv.Started)
	v.Completed = latest(v.Completed, wv.Completed)
	v.Cached = v.Cached || wv.Cached
	if wv.Error != "" {
		v.errMsg = wv.Error
		v.Failed = true
		v.Canceled = strings.Contains(wv.Error, "context canceled")
	}
	return v
}

// Trace returns the trace merged so far. The vertices are shared with the
// parser; later lines keep updating them.
//
// The trace starts with the earliest start of a vertex that was not cached,
// or of any vertex when all were cached: BuildKit can replay a cached vertex
// that an earlier build ran (on the docker driver, the FROM of a shared base
// image) with that build's timestamps.
func (p *Parser) Trace() *BuildTrace {
	t := &BuildTrace{
		Source:   p.source,
		Vertices: make(map[string]*Vertex, len(p.vertices)),
		Order:    append([]string(nil), p.order...),
		Warnings: append([]string(nil), p.warnings...),
	}
	// The docker driver can report a vertex with an earlier build's start:
	// a cached vertex replayed from that build, or an image source (FROM)
	// shared with it. A build always loads its definition first, so the
	// start comes from vertices that are neither cached nor FROM, then from
	// cached ones, then from FROM vertices.
	var cachedStart, fromStarted *time.Time
	for _, d := range p.order {
		v := p.vertices[d]
		t.Vertices[d] = v
		switch {
		case isFromVertex(v):
			fromStarted = earliest(fromStarted, v.Started)
		case v.Cached:
			cachedStart = earliest(cachedStart, v.Started)
		default:
			t.Started = earliest(t.Started, v.Started)
		}
		t.Completed = latest(t.Completed, v.Completed)
	}
	if t.Started == nil {
		t.Started = cachedStart
	}
	if t.Started == nil {
		t.Started = fromStarted
	}
	return t
}

// isFromVertex reports whether v is the vertex of a FROM step.
func isFromVertex(v *Vertex) bool {
	text, ok := parseStepVertexName(v.Name())
	return ok && strings.HasPrefix(text, "FROM ")
}

// ParseStream reads a whole rawjson stream. Lines longer than 4 MiB are an
// error; non-JSON lines become warnings.
func ParseStream(r io.Reader, source string) (*BuildTrace, error) {
	p := NewParser(source)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), maxLineBytes)
	for sc.Scan() {
		p.Line(sc.Bytes())
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("reading %s progress stream: %w", source, err)
	}
	return p.Trace(), nil
}

func earliest(a, b *time.Time) *time.Time {
	if b == nil || (a != nil && !b.Before(*a)) {
		return a
	}
	c := *b
	return &c
}

func latest(a, b *time.Time) *time.Time {
	if b == nil || (a != nil && !b.After(*a)) {
		return a
	}
	c := *b
	return &c
}
