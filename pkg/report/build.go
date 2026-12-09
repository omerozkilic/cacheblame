package report

// Build describes the build that build or explain explained. Durations are
// ISO 8601 (see FormatDuration) with an integer millisecond twin;
// timestamps are RFC 3339 UTC and come from the build trace.
type Build struct {
	// Ref is the BuildKit build-history reference, <builder>/<node>/<id>.
	Ref     string  `json:"ref,omitempty"`
	Builder Builder `json:"builder"`
	Source  *Source `json:"source,omitempty"`
	// CacheImports and CacheExports hold the non-secret attributes of
	// --cache-from and --cache-to; credentials are never included. nil is
	// absent, an empty slice encodes as [].
	CacheImports []CacheRef `json:"cacheImports,omitzero"`
	CacheExports []CacheRef `json:"cacheExports,omitzero"`
	StartedAt    string     `json:"startedAt,omitempty"`
	CompletedAt  string     `json:"completedAt,omitempty"`
	Duration     string     `json:"duration,omitempty"`
	DurationMs   int64      `json:"durationMs,omitempty"`
	// Fingerprint is the id of the fingerprint recorded for this build, if
	// one was stored.
	Fingerprint string `json:"fingerprint,omitempty"`
}

// Builder identifies a BuildKit builder.
type Builder struct {
	Name            string `json:"name,omitempty"`
	Node            string `json:"node,omitempty"`
	Driver          string `json:"driver,omitempty"`
	BuildKitVersion string `json:"buildkitVersion,omitempty"`
}

// Source is the version-control state of the build context.
type Source struct {
	VCS    string `json:"vcs,omitempty"`
	Commit string `json:"commit,omitempty"`
	Ref    string `json:"ref,omitempty"`
	Dirty  bool   `json:"dirty"`
}

// CacheRef is a cache source or destination. Type is an open string; known
// values: builder, registry, local, gha, s3, azblob, inline.
type CacheRef struct {
	Type  string `json:"type,omitempty"`
	Ref   string `json:"ref,omitempty"`
	Scope string `json:"scope,omitempty"`
	Name  string `json:"name,omitempty"`
	Mode  string `json:"mode,omitempty"`
}

// BaselineKind says what a build was compared with. It is an open string;
// cache-source and base-branch are reserved.
type BaselineKind string

// Known baseline kinds.
const (
	BaselineNone               BaselineKind = "none"
	BaselinePreviousLocalBuild BaselineKind = "previous-local-build"
)

// Known values of Baseline.TiedBy.
const (
	TiedBySameBuilder = "same-builder"
	TiedByCacheExport = "cache-export"
)

// Baseline is what the build was compared with. TiedBy says why it is the
// cache the build had; it is empty when the baseline is not tied, and causes
// are then possible.
type Baseline struct {
	Kind                     BaselineKind `json:"kind"`
	ID                       string       `json:"id,omitempty"`
	CreatedAt                string       `json:"createdAt,omitempty"`
	Source                   *Source      `json:"source,omitempty"`
	Builder                  *Builder     `json:"builder,omitempty"`
	BuildRef                 string       `json:"buildRef,omitempty"`
	CacheSource              *CacheRef    `json:"cacheSource,omitempty"`
	TiedBy                   string       `json:"tiedBy,omitempty"`
	FingerprintSchemaVersion int          `json:"fingerprintSchemaVersion,omitempty"`
	Note                     string       `json:"note,omitempty"`
}

// Known values of TraceSummary.Source.
const (
	TraceSourceRawJSON = "rawjson"
	TraceSourceHistory = "history"
)

// TraceSummary counts the Dockerfile steps that ran as build vertices.
type TraceSummary struct {
	Source     string `json:"source"`
	Steps      int    `json:"steps"`
	Cached     int    `json:"cached"`
	Executed   int    `json:"executed"`
	Failed     int    `json:"failed"`
	NotRun     int    `json:"notRun"`
	Duration   string `json:"duration,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
}

// StepRef is a Dockerfile step: Step of Of across the whole Dockerfile and
// StageStep within Stage. Instruction is shown as written, values masked.
type StepRef struct {
	Step        int      `json:"step"`
	Of          int      `json:"of"`
	Stage       string   `json:"stage"`
	StageStep   int      `json:"stageStep"`
	Instruction string   `json:"instruction"`
	Location    Location `json:"location"`
	DurationMs  int64    `json:"durationMs,omitempty"`
}

// Consequences lists the steps after the first miss that re-ran. RerunSteps
// is ascending and must be non-nil.
type Consequences struct {
	RerunSteps []int         `json:"rerunSteps"`
	Stages     []string      `json:"stages,omitzero"`
	Steps      []Consequence `json:"steps,omitzero"`
}

// Consequence is a re-run step and why it re-ran.
type Consequence struct {
	StepRef
	Because Because `json:"because"`
}

// Known values of Because.Kind.
const (
	BecauseParentStep      = "parent-step"
	BecauseUpstreamStage   = "upstream-stage"
	BecauseIndependentMiss = "independent-miss"
)

// Because says why a step re-ran: its parent step missed (Step), an
// upstream stage missed (Stage, Step and, when applicable, Code "CB101"), or
// it is another miss root.
type Because struct {
	Kind  string `json:"kind"`
	Step  int    `json:"step,omitempty"`
	Stage string `json:"stage,omitempty"`
	Code  string `json:"code,omitempty"`
}

// LossMethodRerunStepDurations is the only v0.2 value of Loss.Method.
const LossMethodRerunStepDurations = "rerun-step-durations"

// Loss estimates the time the misses cost: DurationMs sums the durations
// of the first miss and the re-run steps, WallClockMs is the union of their
// intervals. It is an upper bound and is not split per cause.
type Loss struct {
	Duration    string `json:"duration"`
	DurationMs  int64  `json:"durationMs"`
	WallClock   string `json:"wallClock,omitempty"`
	WallClockMs int64  `json:"wallClockMs,omitempty"`
	Steps       []int  `json:"steps,omitzero"`
	Method      string `json:"method"`
	Note        string `json:"note,omitempty"`
}
