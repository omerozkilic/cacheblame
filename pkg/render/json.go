package render

import (
	"encoding/json"
	"io"

	"github.com/omerozkilic/cacheblame/pkg/report"
)

// JSON writes r as indented JSON followed by a newline. HTML characters are
// not escaped, so instruction text keeps its <, > and & as written. The
// options are accepted for symmetry with the other renderers and are unused.
func JSON(w io.Writer, r *report.Report, _ Options) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(r)
}
