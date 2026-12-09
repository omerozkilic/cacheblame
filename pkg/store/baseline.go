package store

import (
	"sort"
	"time"

	"github.com/omerozkilic/cacheblame/pkg/fingerprint"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

// Query describes the current build for baseline selection.
type Query struct {
	// StartedAt is when the current build started; only records that
	// completed before it are candidates. Zero disables the check.
	StartedAt time.Time
	// Builder and Node identify the builder the build ran on.
	Builder, Node string
	// CacheImports are the build's --cache-from references.
	CacheImports []report.CacheRef
	// FirstMissStep is the step of the first miss, 0 for a hit.
	FirstMissStep int
	// KeyID is the digest-key id of the current build (Keyer.ID); records
	// with another id are not comparable.
	KeyID string
}

// Selection is the chosen baseline. Baseline is nil when there is none
// (a first run). TiedBy is report.TiedBySameBuilder,
// report.TiedByCacheExport or "" for an untied baseline, which comes with
// a baseline-not-tied notice.
type Selection struct {
	Baseline *fingerprint.Fingerprint
	TiedBy   string
	Notices  []report.Notice
}

// SelectBaseline picks the baseline of the current build from cands
// (design §4.4). Candidates must have q.KeyID and have completed before
// q.StartedAt; they are ranked newest first by completion time, then by id
// descending. The first rule that matches wins:
//
//  1. the newest record of the same builder (name and node) whose trace
//     reached the first-miss step: tied by same-builder;
//  2. the newest record whose cache exports overlap the build's cache
//     imports: tied by cache-export;
//  3. the newest record of any kind: untied, with a baseline-not-tied
//     notice;
//  4. none.
//
// Records with another digest-key id add one store-record-skipped notice.
// cands is not modified.
func SelectBaseline(cands []*fingerprint.Fingerprint, q Query) Selection {
	var sel Selection
	type ranked struct {
		f  *fingerprint.Fingerprint
		at time.Time
	}
	var rs []ranked
	var otherKey skipped
	for _, f := range cands {
		if f == nil {
			continue
		}
		if f.DigestKey.ID != q.KeyID {
			otherKey[skipOtherDigestKey]++
			continue
		}
		at, ok := completedAt(f)
		if !q.StartedAt.IsZero() && (!ok || !at.Before(q.StartedAt)) {
			continue
		}
		rs = append(rs, ranked{f: f, at: at})
	}
	sel.Notices = otherKey.notices()
	sort.SliceStable(rs, func(i, j int) bool {
		if !rs[i].at.Equal(rs[j].at) {
			return rs[i].at.After(rs[j].at)
		}
		return rs[i].f.ID > rs[j].f.ID
	})
	if len(rs) == 0 {
		return sel
	}
	for _, r := range rs {
		if sameBuilder(r.f, q) && reached(r.f, q.FirstMissStep) {
			sel.Baseline, sel.TiedBy = r.f, report.TiedBySameBuilder
			return sel
		}
	}
	for _, r := range rs {
		if overlap(r.f.Build.CacheExports, q.CacheImports) {
			sel.Baseline, sel.TiedBy = r.f, report.TiedByCacheExport
			return sel
		}
	}
	sel.Baseline = rs[0].f
	sel.Notices = append(sel.Notices, report.Notice{
		Kind:    report.NoticeBaselineNotTied,
		Message: "the baseline was built on another builder and shares no cache export with this build, so it may not be the cache this build used; causes are possible, not likely",
	})
	return sel
}

func sameBuilder(f *fingerprint.Fingerprint, q Query) bool {
	b := f.Build.Builder
	return q.Builder != "" && b.Name == q.Builder && b.Node == q.Node
}

// reached reports whether f's build got through step: its trace has the
// step without an error, or the build succeeded. Every record reaches
// step 0 (a hit has no first miss).
func reached(f *fingerprint.Fingerprint, step int) bool {
	if step <= 0 || f.Build.Outcome == "succeeded" {
		return true
	}
	if f.Trace == nil {
		return false
	}
	for _, s := range f.Trace.Steps {
		if s.Step == step {
			return !s.Error
		}
	}
	return false
}

// overlap reports whether an export is one of the imports. References
// match on type, ref, scope and name (mode is export-only). Local caches
// record no path, so they cannot be told apart and never match.
func overlap(exports, imports []report.CacheRef) bool {
	for _, e := range exports {
		if e.Type == "" || e.Type == "local" {
			continue
		}
		for _, i := range imports {
			if e.Type == i.Type && e.Ref == i.Ref && e.Scope == i.Scope && e.Name == i.Name {
				return true
			}
		}
	}
	return false
}
