package analyze

import (
	"slices"
	"time"

	"github.com/omerozkilic/cacheblame/pkg/report"
)

// loss estimates the time the misses cost (design §5.6): the summed
// durations of the first miss and the re-run steps, and the union of their
// intervals, so that steps of parallel stages count once. It is nil when
// none of those steps has timestamps.
func (c *ruleCtx) loss(first int, rerun []int) *report.Loss {
	steps := append([]int{first}, rerun...)
	slices.Sort(steps)
	type interval struct{ start, end time.Time }
	var spans []interval
	var sum int64
	for _, n := range steps {
		s, ok := c.status[n]
		if !ok || s.StartedAt == nil {
			continue
		}
		sum += s.DurationMs
		spans = append(spans, interval{*s.StartedAt, s.StartedAt.Add(time.Duration(s.DurationMs) * time.Millisecond)})
	}
	if len(spans) == 0 {
		return nil
	}
	slices.SortFunc(spans, func(a, b interval) int { return a.start.Compare(b.start) })
	var wall time.Duration
	cur := spans[0]
	for _, sp := range spans[1:] {
		if sp.start.After(cur.end) {
			wall += cur.end.Sub(cur.start)
			cur = sp
			continue
		}
		if sp.end.After(cur.end) {
			cur.end = sp.end
		}
	}
	wall += cur.end.Sub(cur.start)
	return &report.Loss{
		Duration:    report.FormatDuration(sum),
		DurationMs:  sum,
		WallClock:   report.FormatDuration(wall.Milliseconds()),
		WallClockMs: wall.Milliseconds(),
		Steps:       steps,
		Method:      report.LossMethodRerunStepDurations,
		Note:        lossNote,
	}
}
