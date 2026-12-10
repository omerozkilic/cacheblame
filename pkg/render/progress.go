package render

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/omerozkilic/cacheblame/pkg/redact"
	"github.com/omerozkilic/cacheblame/pkg/trace"
)

// Progress re-renders a BuildKit rawjson stream as plain progress on stderr
// (design §7.3):
//
//	#N name
//	#N CACHED
//	#N DONE 1.2s
//	#N ERROR <msg>
//	#N CANCELED
//	#N <t> <log line>
//
// #N numbers vertices in the order they start; a vertex BuildKit announces
// before it runs is printed only once it starts, is cached or ends. Lines that are not JSON (warnings,
// the failure code frame, "ERROR: …") are copied through as they are. Every
// name, error message, log line and warning passes through the masker; a nil
// masker (--redact off) still masks credentials. Progress is not safe for
// concurrent use.
type Progress struct {
	w        io.Writer
	m        *redact.Masker
	silent   bool
	err      error // first write error; later writes are skipped
	vertices map[string]*progressVertex
	order    []*progressVertex
	last     int // number of the vertex that wrote the last line, 0 for none or a warning
	next     int // number given to the last vertex printed
	wrote    bool
}

type progressVertex struct {
	num       int // 0 until the vertex prints its first line
	name      string
	named     bool
	finished  bool
	started   *time.Time
	partial   []byte     // log data after the last newline
	partialAt *time.Time // timestamp of the chunk that began partial
	inKey     bool       // inside a PEM private key block in the logs
}

// NewProgress returns a renderer writing to w. mode is the user's --progress
// value: "quiet" and "none" write nothing; "plain" (and "auto", which the
// caller may pass through) write the plain re-render.
func NewProgress(w io.Writer, m *redact.Masker, mode string) *Progress {
	return &Progress{
		w:        w,
		m:        m,
		silent:   mode == "quiet" || mode == "none",
		vertices: map[string]*progressVertex{},
	}
}

// Handle renders one parsed line.
func (p *Progress) Handle(ev trace.Event) {
	if p.silent {
		return
	}
	if ev.Warning != "" {
		p.warning(ev.Warning)
	}
	for _, v := range ev.Vertexes {
		p.vertex(v)
	}
	for _, l := range ev.Logs {
		p.log(l)
	}
}

// Close flushes log lines that did not end with a newline, in vertex order.
func (p *Progress) Close() {
	if p.silent {
		return
	}
	for _, pv := range p.order {
		p.flushPartial(pv)
	}
}

func (p *Progress) warning(s string) {
	if p.last != 0 {
		p.write("\n")
	}
	p.last = 0
	p.write(p.m.String(s) + "\n")
}

func (p *Progress) lookup(digest string) *progressVertex {
	pv, ok := p.vertices[digest]
	if !ok {
		pv = &progressVertex{}
		p.vertices[digest] = pv
		p.order = append(p.order, pv)
	}
	return pv
}

func (p *Progress) vertex(v *trace.Vertex) {
	pv := p.lookup(v.Digest)
	pv.started = v.Started
	if v.Name() != "" {
		pv.name = v.Name()
	}
	if v.Started == nil && !v.Cached && v.Completed == nil && !v.Failed && !v.Canceled {
		return // announced, not running yet
	}
	p.header(pv)
	if pv.finished {
		return
	}
	switch {
	case v.Canceled:
		p.flushPartial(pv)
		pv.finished = true
		p.line(pv, "CANCELED")
	case v.Failed:
		p.flushPartial(pv)
		pv.finished = true
		p.line(pv, "ERROR "+p.m.String(v.ErrorMessage()))
	case v.Cached:
		p.flushPartial(pv)
		pv.finished = true
		p.line(pv, "CACHED")
	case v.Completed != nil:
		p.flushPartial(pv)
		pv.finished = true
		if v.Started != nil {
			p.line(pv, fmt.Sprintf("DONE %.1fs", v.Completed.Sub(*v.Started).Seconds()))
		} else {
			p.line(pv, "DONE")
		}
	}
}

// header prints the vertex name once, before its first other line.
func (p *Progress) header(pv *progressVertex) {
	if !pv.named && pv.name != "" {
		pv.named = true
		p.line(pv, p.m.String(pv.name))
	}
}

func (p *Progress) log(l trace.Log) {
	pv := p.lookup(l.Vertex)
	p.header(pv)
	data := l.Data
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			if len(pv.partial) == 0 {
				pv.partialAt = l.Timestamp
			}
			pv.partial = append(pv.partial, data...)
			return
		}
		at := l.Timestamp
		if len(pv.partial) > 0 {
			at = pv.partialAt
		}
		text := append(pv.partial, data[:i]...)
		pv.partial, pv.partialAt = nil, nil
		p.logLine(pv, at, string(text))
		data = data[i+1:]
	}
}

func (p *Progress) flushPartial(pv *progressVertex) {
	if len(pv.partial) == 0 {
		return
	}
	text, at := string(pv.partial), pv.partialAt
	pv.partial, pv.partialAt = nil, nil
	p.logLine(pv, at, text)
}

var (
	keyBegin = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)
	keyEnd   = regexp.MustCompile(`-----END [A-Z0-9 ]*PRIVATE KEY-----`)
)

// logLine writes one log line. Lines inside a PEM private key block are
// replaced as a whole, because credential masking sees one line at a time.
func (p *Progress) logLine(pv *progressVertex, at *time.Time, text string) {
	text = strings.TrimSuffix(text, "\r")
	switch {
	case pv.inKey:
		if keyEnd.MatchString(text) {
			pv.inKey = false
		}
		text = redact.Mask
	case keyBegin.MatchString(text) && !keyEnd.MatchString(text):
		pv.inKey = true
		text = p.m.String(text)
	default:
		text = p.m.String(text)
	}
	if at != nil && pv.started != nil {
		text = fmt.Sprintf("%.3f %s", at.Sub(*pv.started).Seconds(), text)
	}
	p.line(pv, text)
}

// line writes "#N text", separating blocks of different vertices with a
// blank line as buildx does.
func (p *Progress) line(pv *progressVertex, text string) {
	if pv.num == 0 {
		p.next++
		pv.num = p.next
	}
	if p.wrote && p.last != pv.num {
		p.write("\n")
	}
	p.last = pv.num
	p.write(fmt.Sprintf("#%d %s\n", pv.num, text))
}

func (p *Progress) write(s string) {
	if p.err != nil {
		return
	}
	p.wrote = true
	_, p.err = io.WriteString(p.w, s)
}
