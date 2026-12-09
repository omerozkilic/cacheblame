package report

import (
	"cmp"
	"slices"
)

// Cause explains why a missed step missed. It has the shape of a Finding
// plus the step it explains (ARCHITECTURE §6 step numbering).
type Cause struct {
	Finding
	Step int `json:"step"`
}

// SortCauses sorts causes by step, code, location file, location line and
// summary.
func SortCauses(cs []Cause) {
	slices.SortStableFunc(cs, func(a, b Cause) int {
		return cmp.Or(
			cmp.Compare(a.Step, b.Step),
			cmp.Compare(a.Code, b.Code),
			cmp.Compare(a.Location.File, b.Location.File),
			cmp.Compare(a.Location.Line, b.Location.Line),
			cmp.Compare(a.Summary, b.Summary),
		)
	})
}
