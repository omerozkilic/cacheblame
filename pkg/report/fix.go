package report

// FixKind names the kind of a fix. It is an open string: consumers treat
// kinds they do not know as FixManual.
type FixKind string

// Known fix kinds.
const (
	FixDockerignoreAppend FixKind = "dockerignore-append"
	FixPinBaseImage       FixKind = "pin-base-image"
	FixReorderCopy        FixKind = "reorder-copy"
	FixMoveArgLater       FixKind = "move-arg-later"
	FixManual             FixKind = "manual"
)

// Fix is a suggested remedy. Safe means an agent may apply Edits without
// review. Manual fixes have no edits. File and Lines are the semantic form
// of dockerignore-append fixes.
type Fix struct {
	Kind        FixKind  `json:"kind"`
	Safe        bool     `json:"safe"`
	Description string   `json:"description"`
	File        string   `json:"file,omitempty"`
	Lines       []string `json:"lines,omitempty"`
	Edits       []Edit   `json:"edits,omitempty"`
}

// Edit replaces the whole lines StartLine..EndLine (1-based, inclusive) of
// File with Replacement. An empty Replacement deletes the lines. Create marks
// a file that does not exist yet; its edit has StartLine and EndLine 0.
type Edit struct {
	File        string   `json:"file"`
	Create      bool     `json:"create,omitempty"`
	StartLine   int      `json:"startLine"`
	EndLine     int      `json:"endLine"`
	Replacement []string `json:"replacement"`
}
