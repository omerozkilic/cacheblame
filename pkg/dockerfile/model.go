package dockerfile

import "fmt"

// Range is a 1-based, inclusive range of source lines.
type Range struct{ StartLine, EndLine int }

// Directive is a parser directive such as "# syntax=".
type Directive struct {
	Value    string
	Location Range
}

// Warning is a parser warning, such as an empty continuation line.
type Warning struct {
	Message  string
	Location Range
}

// File is a parsed Dockerfile.
type File struct {
	Path     string     // slash-separated, as given by the caller
	Lines    []string   // source lines without line terminators ("\r" stripped)
	Syntax   *Directive // "# syntax=", nil if absent
	Escape   rune
	MetaArgs []Arg // ARGs before the first FROM
	Stages   []Stage
	Warnings []Warning
}

// Stage is a build stage, started by a FROM instruction.
type Stage struct {
	Index        int
	Name         string // lower-cased, "" when unnamed
	Base         BaseRef
	Platform     string // raw --platform value
	Location     Range  // the FROM instruction
	Instructions []Instruction
}

// Instruction is one instruction of a stage, after its FROM.
type Instruction struct {
	Kind     string // upper-cased: "COPY", "ADD", "RUN", "ARG", "ENV", ...
	Original string // single-line form; never render it for ARG/ENV (values)
	Location Range
	Copy     *Copy // COPY and ADD
	Run      *Run
	Args     []Arg // ARG
}

// Copy holds the operands and flags of a COPY or ADD instruction, as written.
type Copy struct {
	IsAdd    bool
	Sources  []string // as written; heredoc sources are not listed
	Dest     string
	From     string   // --from as written, "" when absent
	Excludes []string // --exclude
	Parents  bool
	Chown    string
	Chmod    string
	Link     bool
	Heredoc  bool // sources are heredocs
}

// Run holds the command of a RUN instruction.
type Run struct {
	Command  string   // shell form joined with " "; exec form joined with " "
	Heredocs []string // heredoc bodies
}

// Arg is one variable declared by an ARG instruction. Its default value is
// kept unexported and is never formatted (D8).
type Arg struct {
	Name       string
	HasDefault bool
	Location   Range
	value      string // default; unexported, never rendered (D8)
}

// String returns the variable name only, never the default value.
func (a Arg) String() string { return a.Name }

// GoString returns the variable name only, never the default value.
func (a Arg) GoString() string { return a.Name }

// Format implements fmt.Formatter so that every verb, including %+v and %#v,
// prints the variable name only.
func (a Arg) Format(s fmt.State, _ rune) { _, _ = fmt.Fprint(s, a.Name) }

// BaseKind classifies what a base reference points to.
type BaseKind int

// Base reference kinds.
const (
	BaseImage      BaseKind = iota // a registry image
	BaseStage                      // an earlier build stage, see BaseRef.StageIndex
	BaseScratch                    // the empty image "scratch"
	BaseUnresolved                 // cannot be resolved statically, e.g. an ARG without a default
)

// TagKind classifies the tag of a resolved image reference.
type TagKind int

// Tag kinds.
const (
	TagNone   TagKind = iota // no tag, e.g. "alpine" or "alpine@sha256:..."
	TagLatest                // the tag "latest"
	TagOther                 // any other tag
)

// BaseRef is a base image reference, as used by FROM or COPY --from.
//
// The resolved reference is kept unexported and is never formatted: it may
// contain ARG default values (D8). Every fmt verb and String/GoString print Raw.
type BaseRef struct {
	Raw        string // as written, e.g. "golang:${GO_VERSION}-alpine"
	Kind       BaseKind
	StageIndex int    // valid when Kind == BaseStage
	resolved   string // expanded; may contain ARG defaults (D8), never exported
}

// ParseError is a Dockerfile parse error. Line is always >= 1.
type ParseError struct {
	Path string
	Line int
	Msg  string
}

func (e *ParseError) Error() string { return fmt.Sprintf("%s:%d: %s", e.Path, e.Line, e.Msg) }
