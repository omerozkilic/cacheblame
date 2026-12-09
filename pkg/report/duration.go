package report

import (
	"strconv"
	"strings"
)

// FormatDuration formats ms as an ISO 8601 duration of whole seconds,
// rounded half up, that always ends in seconds: 0 → "PT0S",
// 41870 → "PT42S", 65000 → "PT1M5S", 3602000 → "PT1H2S". Negative values
// format as "PT0S".
func FormatDuration(ms int64) string {
	s := max(ms, 0)
	s = (s + 500) / 1000
	var b strings.Builder
	b.WriteString("PT")
	if h := s / 3600; h > 0 {
		b.WriteString(strconv.FormatInt(h, 10))
		b.WriteByte('H')
	}
	if m := s % 3600 / 60; m > 0 {
		b.WriteString(strconv.FormatInt(m, 10))
		b.WriteByte('M')
	}
	b.WriteString(strconv.FormatInt(s%60, 10))
	b.WriteByte('S')
	return b.String()
}
