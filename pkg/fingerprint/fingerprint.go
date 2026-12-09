package fingerprint

import "github.com/omerozkilic/cacheblame/pkg/report"

// Kind and SchemaVersion identify fingerprint format v1. The schema version
// is independent of the report's; fields are additive within it.
const (
	Kind          = "cacheblame.fingerprint"
	SchemaVersion = 1
)

// Fingerprint is what is recorded about one build (design §4.1). No field
// holds a vertex name, a log line, an error message or a plain build-arg, env
// or label value: values are keyed digests ("hmac:…") and instructions are
// stored as a keyed digest plus a masked display form.
type Fingerprint struct {
	Kind          string `json:"kind"`
	SchemaVersion int    `json:"schemaVersion"`
	// ID is the UTC start time plus a random suffix; it is also the record's
	// file name.
	ID         string     `json:"id"`
	Tool       Tool       `json:"tool"`
	DigestKey  DigestKey  `json:"digestKey,omitzero"`
	Algorithms Algorithms `json:"algorithms,omitzero"`
	Key        KeyRef     `json:"key,omitzero"`
	// Source is the version-control state of the context, if known.
	Source  *report.Source `json:"source,omitempty"`
	Build   BuildMeta      `json:"build,omitzero"`
	Context *Context       `json:"context,omitempty"`
	Stages  []Stage        `json:"stages,omitzero"`
	Trace   *Trace         `json:"trace,omitempty"`
}

// Tool names the program that wrote the fingerprint.
type Tool struct {
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
}

// DigestKey identifies the key of every keyed digest in the fingerprint.
// It is empty when no key was available; value digests are then omitted.
type DigestKey struct {
	Alg string `json:"alg,omitempty"`
	ID  string `json:"id,omitempty"`
}

// Algorithms holds the algorithm id of each digest kind (AlgFile,
// AlgInstruction, AlgValue).
type Algorithms struct {
	File        string `json:"file,omitempty"`
	Instruction string `json:"instruction,omitempty"`
	Value       string `json:"value,omitempty"`
}

// KeyRef is the store key the fingerprint is grouped under: builds with the
// same key are baselines for each other.
type KeyRef struct {
	// ID is 32 hex digits.
	ID       string `json:"id,omitempty"`
	Target   string `json:"target,omitempty"`
	Platform string `json:"platform,omitempty"`
}

// BuildMeta describes the build invocation.
type BuildMeta struct {
	// Ref is the BuildKit build-history reference, <builder>/<node>/<id>.
	Ref         string `json:"ref,omitempty"`
	StartedAt   string `json:"startedAt,omitempty"`
	CompletedAt string `json:"completedAt,omitempty"`
	// Outcome is "succeeded", "failed" or "canceled".
	Outcome    string         `json:"outcome,omitempty"`
	Builder    report.Builder `json:"builder,omitzero"`
	Dockerfile DockerfileRef  `json:"dockerfile,omitzero"`
	IgnoreFile *FileRef       `json:"ignoreFile,omitempty"`
	// CacheImports and CacheExports hold the non-secret attributes of
	// --cache-from and --cache-to. nil is absent; an empty slice encodes
	// as [].
	CacheImports []report.CacheRef `json:"cacheImports,omitzero"`
	CacheExports []report.CacheRef `json:"cacheExports,omitzero"`
	NoCache      bool              `json:"noCache"`
	// Args maps build-arg names to their keyed digests.
	Args          map[string]Arg `json:"args,omitempty"`
	NamedContexts []NamedContext `json:"namedContexts,omitzero"`
}

// DockerfileRef is the Dockerfile used by the build.
type DockerfileRef struct {
	// Path is relative to the context where possible (redact.DisplayPath).
	Path   string `json:"path,omitempty"`
	Digest string `json:"digest,omitempty"`
	// Syntax is the frontend image of a # syntax= directive.
	Syntax string `json:"syntax,omitempty"`
}

// FileRef is a file recorded by path and keyed digest.
type FileRef struct {
	Path   string `json:"path,omitempty"`
	Digest string `json:"digest,omitempty"`
}

// Known values of Arg.Origin.
const (
	OriginCLI     = "cli"
	OriginEnv     = "env"
	OriginDefault = "default"
)

// Arg is a build argument's keyed digest and where its value came from.
type Arg struct {
	Digest string `json:"digest,omitempty"`
	Origin string `json:"origin,omitempty"`
}

// NamedContext is a --build-context name. Named contexts are not
// fingerprinted in v1, so Supported is false.
type NamedContext struct {
	Name      string `json:"name"`
	Supported bool   `json:"supported"`
}

// Stage is one build stage.
type Stage struct {
	Index int    `json:"index"`
	Name  string `json:"name,omitempty"`
	Base  Base   `json:"base,omitzero"`
	Steps []Step `json:"steps,omitzero"`
}

// Base is a stage's FROM reference. Resolved is omitted when its expansion
// used an ARG value, because the expanded text could reveal the value.
type Base struct {
	Written  string `json:"written,omitempty"`
	Resolved string `json:"resolved,omitempty"`
	Digest   string `json:"digest,omitempty"`
}

// Step is one Dockerfile instruction, numbered like the report's steps.
type Step struct {
	Step        int         `json:"step"`
	StageStep   int         `json:"stageStep"`
	Keyword     string      `json:"keyword"`
	Location    Location    `json:"location,omitzero"`
	Instruction Instruction `json:"instruction,omitzero"`
	// Values maps the ARG, ENV and LABEL names the instruction can observe
	// to keyed digests of their values.
	Values map[string]string `json:"values,omitempty"`
	Inputs *Inputs           `json:"inputs,omitempty"`
}

// Location is a line range in the Dockerfile.
type Location struct {
	Line    int `json:"line,omitempty"`
	EndLine int `json:"endLine,omitempty"`
}

// Instruction is an instruction's keyed digest over its normalized form and
// its masked display text.
type Instruction struct {
	Digest  string `json:"digest,omitempty"`
	Display string `json:"display,omitempty"`
}

// Inputs are what a COPY or ADD step reads.
type Inputs struct {
	Sources   []Source   `json:"sources,omitzero"`
	Selection *Selection `json:"selection,omitempty"`
}

// Source is one input of a COPY or ADD step: From is "context",
// "stage:<name>", "image:<ref>" or a named context; Patterns are the
// sources as written.
type Source struct {
	From     string   `json:"from"`
	Patterns []string `json:"patterns,omitzero"`
}

// Selection is the selector of a context COPY or ADD step and the keyed
// digest of what it selects.
type Selection struct {
	Selector Selector `json:"selector"`
	Digest   string   `json:"digest,omitempty"`
}

// Selector is a COPY or ADD selector with its sources as written.
type Selector struct {
	Src      []string `json:"src,omitzero"`
	Wildcard bool     `json:"wildcard"`
	Exclude  []string `json:"exclude,omitempty"`
	Parents  bool     `json:"parents"`
	Follow   bool     `json:"follow"`
}

// Trace holds the per-step cache status of the build.
type Trace struct {
	// Source is report.TraceSourceRawJSON or report.TraceSourceHistory.
	Source string      `json:"source,omitempty"`
	Steps  []TraceStep `json:"steps,omitzero"`
}

// TraceStep is one step's cache status and timing.
type TraceStep struct {
	Step       int    `json:"step"`
	Cached     bool   `json:"cached"`
	StartedAt  string `json:"startedAt,omitempty"`
	DurationMs int64  `json:"durationMs"`
	Error      bool   `json:"error"`
}
