package dockerfile

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"github.com/moby/buildkit/frontend/dockerfile/instructions"
	"github.com/moby/buildkit/frontend/dockerfile/parser"
)

// Parse parses src as the Dockerfile at name (slash-separated). All errors are
// *ParseError and carry a line number >= 1.
//
// No BuildKit linter is run (ADR-0012): cacheblame reports cache-related
// codes only. Parser warnings are kept in File.Warnings.
func Parse(name string, src []byte) (*File, error) {
	src = bytes.ReplaceAll(src, []byte("\r\n"), []byte("\n"))
	f := &File{Path: name, Lines: splitLines(src)}

	res, err := parser.Parse(bytes.NewReader(src))
	if err != nil {
		return nil, f.parseError(err, 0)
	}
	f.Escape = res.EscapeToken

	if ref, _, loc, ok := parser.DetectSyntax(src); ok {
		f.Syntax = &Directive{Value: ref, Location: rangeOf(loc)}
	}
	for _, w := range res.Warnings {
		f.Warnings = append(f.Warnings, mapWarning(w))
	}

	for _, node := range res.AST.Children {
		v, err := instructions.ParseInstruction(node)
		if err != nil {
			return nil, f.parseError(err, node.StartLine)
		}
		if err := f.add(node, v); err != nil {
			return nil, f.parseError(err, node.StartLine)
		}
	}
	return f, nil
}

// add maps one parsed instruction into the model.
func (f *File) add(node *parser.Node, v any) error {
	loc := Range{node.StartLine, node.EndLine}
	in := Instruction{}
	switch c := v.(type) {
	case *instructions.Stage:
		f.Stages = append(f.Stages, Stage{
			Index:    len(f.Stages),
			Name:     c.Name,
			Base:     f.ResolveRef(c.BaseName, len(f.Stages)),
			Platform: c.Platform,
			Location: loc,
		})
		return nil
	case *instructions.ArgCommand:
		in.Args = mapArgs(c, loc)
		if len(f.Stages) == 0 {
			f.MetaArgs = append(f.MetaArgs, in.Args...)
			return nil
		}
	case *instructions.CopyCommand:
		in.Copy = mapCopy(c)
	case *instructions.AddCommand:
		in.Copy = mapAdd(c)
	case *instructions.RunCommand:
		in.Run = mapRun(c)
	}
	if len(f.Stages) == 0 {
		// Same rule and message as instructions.Parse.
		return errors.New("no build stage in current context")
	}
	in.Kind = strings.ToUpper(node.Value)
	in.Original = node.Original
	in.Location = loc
	s := &f.Stages[len(f.Stages)-1]
	s.Instructions = append(s.Instructions, in)
	return nil
}

// splitLines splits LF-normalised source into lines without terminators, the
// same way BuildKit's scanner counts them.
func splitLines(src []byte) []string {
	if len(src) == 0 {
		return []string{}
	}
	lines := strings.Split(strings.TrimSuffix(string(src), "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, "\r")
	}
	return lines
}

func rangeOf(loc []parser.Range) Range {
	if len(loc) == 0 {
		return Range{}
	}
	return Range{loc[0].Start.Line, loc[len(loc)-1].End.Line}
}

// emptyContinuationPrefix starts BuildKit's empty-continuation warning, which
// then echoes the whole instruction, values included.
const emptyContinuationPrefix = "Empty continuation line found in: "

func mapWarning(w parser.Warning) Warning {
	msg := w.Short
	if strings.HasPrefix(msg, emptyContinuationPrefix) {
		// The echoed instruction may hold ARG defaults or ENV values (D8);
		// the location already points at it.
		msg = "Empty continuation line found"
	}
	out := Warning{Message: msg}
	if w.Location != nil {
		out.Location = Range{w.Location.Start.Line, w.Location.End.Line}
	}
	return out
}

func mapArgs(c *instructions.ArgCommand, loc Range) []Arg {
	args := make([]Arg, 0, len(c.Args))
	for _, kv := range c.Args {
		a := Arg{Name: kv.Key, Location: loc}
		if kv.Value != nil {
			a.HasDefault = true
			a.value = *kv.Value
		}
		args = append(args, a)
	}
	return args
}

func mapCopy(c *instructions.CopyCommand) *Copy {
	return &Copy{
		Sources:  c.SourcePaths,
		Dest:     c.DestPath,
		From:     c.From,
		Excludes: c.ExcludePatterns,
		Parents:  c.Parents,
		Chown:    c.Chown,
		Chmod:    c.Chmod,
		Link:     c.Link,
		Heredoc:  len(c.SourceContents) > 0,
	}
}

func mapAdd(c *instructions.AddCommand) *Copy {
	return &Copy{
		IsAdd:    true,
		Sources:  c.SourcePaths,
		Dest:     c.DestPath,
		Excludes: c.ExcludePatterns,
		Chown:    c.Chown,
		Chmod:    c.Chmod,
		Link:     c.Link,
		Heredoc:  len(c.SourceContents) > 0,
	}
}

func mapRun(c *instructions.RunCommand) *Run {
	r := &Run{Command: strings.Join(c.CmdLine, " ")}
	for _, h := range c.Files {
		r.Heredocs = append(r.Heredocs, h.Data)
	}
	return r
}

// parseError converts a BuildKit error into a *ParseError. The line comes
// from the error's location when it has one, else from fallback, and is
// clamped to the file.
func (f *File) parseError(err error, fallback int) *ParseError {
	line := fallback
	var le *parser.LocationError
	if errors.As(err, &le) && len(le.Locations) > 0 && len(le.Locations[0]) > 0 {
		line = le.Locations[0][0].Start.Line
	}
	if n := len(f.Lines); line > n {
		line = n
	}
	if line < 1 {
		line = 1
	}
	msg := err.Error()
	if kw := f.keyword(line); kw == "ARG" || kw == "ENV" {
		// BuildKit messages may quote words of the instruction, which can be
		// ARG defaults or ENV values (D8).
		msg = fmt.Sprintf("invalid %s instruction", kw)
	}
	return &ParseError{Path: f.Path, Line: line, Msg: msg}
}

// keyword returns the upper-cased instruction keyword on the given line,
// looking through ONBUILD.
func (f *File) keyword(line int) string {
	if line < 1 || line > len(f.Lines) {
		return ""
	}
	words := strings.Fields(f.Lines[line-1])
	if len(words) > 1 && strings.EqualFold(words[0], "ONBUILD") {
		words = words[1:]
	}
	if len(words) == 0 {
		return ""
	}
	return strings.ToUpper(words[0])
}
