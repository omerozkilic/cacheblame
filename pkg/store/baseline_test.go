package store

import (
	"testing"
	"time"

	"github.com/omerozkilic/cacheblame/pkg/fingerprint"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

// withTrace sets f's builder and the steps its trace reached; a negative
// step number marks the step that failed.
func withTrace(f *fingerprint.Fingerprint, builder, node, outcome string, steps ...int) *fingerprint.Fingerprint {
	f.Build.Builder = report.Builder{Name: builder, Node: node}
	f.Build.Outcome = outcome
	f.Trace = &fingerprint.Trace{Source: report.TraceSourceRawJSON}
	for _, s := range steps {
		ts := fingerprint.TraceStep{Step: s}
		if s < 0 {
			ts = fingerprint.TraceStep{Step: -s, Error: true}
		}
		f.Trace.Steps = append(f.Trace.Steps, ts)
	}
	return f
}

func query() Query {
	return Query{
		StartedAt:     t0.Add(time.Hour),
		Builder:       "default",
		Node:          "default",
		FirstMissStep: 5,
		KeyID:         testDigestID,
	}
}

func baselineID(s Selection) string {
	if s.Baseline == nil {
		return "<none>"
	}
	return s.Baseline.ID
}

func hasNotice(s Selection, kind string) bool {
	for _, n := range s.Notices {
		if n.Kind == kind {
			return true
		}
	}
	return false
}

func TestBaselinePrefersSameBuilderReachingStep(t *testing.T) {
	cands := []*fingerprint.Fingerprint{
		// Newest: other builder.
		withTrace(record("r4", 40), "ci", "ci0", "succeeded", 1, 2, 3, 4, 5, 6),
		// Same builder, but failed at step 3, before the first miss.
		withTrace(record("r3", 30), "default", "default", "failed", 1, 2, -3),
		// Same builder, failed at the first-miss step itself.
		withTrace(record("r2", 20), "default", "default", "failed", 1, 2, 3, 4, -5),
		// Same builder, reached step 5 and failed later.
		withTrace(record("r1", 10), "default", "default", "failed", 1, 2, 3, 4, 5, -6),
		withTrace(record("r0", 0), "default", "default", "succeeded", 1, 2, 3, 4, 5, 6),
	}
	sel := SelectBaseline(cands, query())
	if baselineID(sel) != "r1" || sel.TiedBy != report.TiedBySameBuilder {
		t.Fatalf("baseline = %s tied by %q, want r1 same-builder", baselineID(sel), sel.TiedBy)
	}
	if len(sel.Notices) != 0 {
		t.Errorf("notices = %+v", sel.Notices)
	}

	// Another node of the same builder is not the same builder.
	q := query()
	q.Node = "node1"
	if sel := SelectBaseline(cands, q); sel.TiedBy == report.TiedBySameBuilder {
		t.Errorf("tied by same builder across nodes: %s", baselineID(sel))
	}
}

func TestBaselineSameBuilderWithoutMiss(t *testing.T) {
	// A hit has no first-miss step: the newest record of the builder wins.
	q := query()
	q.FirstMissStep = 0
	cands := []*fingerprint.Fingerprint{
		withTrace(record("r2", 20), "default", "default", "failed", -1),
		withTrace(record("r1", 10), "default", "default", "succeeded", 1),
	}
	if sel := SelectBaseline(cands, q); baselineID(sel) != "r2" || sel.TiedBy != report.TiedBySameBuilder {
		t.Fatalf("baseline = %s tied by %q", baselineID(sel), sel.TiedBy)
	}
}

func TestBaselineCacheExportTie(t *testing.T) {
	exp := report.CacheRef{Type: "registry", Ref: "registry.example/app:cache", Mode: "max"}
	newer := withTrace(record("r3", 30), "ci", "ci0", "succeeded", 1, 2, 3, 4, 5)
	newer.Build.CacheExports = []report.CacheRef{{Type: "registry", Ref: "registry.example/other:cache"}}
	tied := withTrace(record("r2", 20), "ci", "ci1", "succeeded", 1, 2, 3, 4, 5)
	tied.Build.CacheExports = []report.CacheRef{{Type: "gha", Scope: "main"}, exp}
	older := withTrace(record("r1", 10), "ci", "ci2", "succeeded", 1, 2, 3, 4, 5)
	older.Build.CacheExports = []report.CacheRef{exp}

	q := query()
	q.CacheImports = []report.CacheRef{{Type: "registry", Ref: "registry.example/app:cache"}}
	sel := SelectBaseline([]*fingerprint.Fingerprint{older, newer, tied}, q)
	if baselineID(sel) != "r2" || sel.TiedBy != report.TiedByCacheExport {
		t.Fatalf("baseline = %s tied by %q, want r2 cache-export", baselineID(sel), sel.TiedBy)
	}
	if hasNotice(sel, report.NoticeBaselineNotTied) {
		t.Error("tied baseline has a baseline-not-tied notice")
	}

	// Local caches record no path, so they cannot be told apart and never tie.
	local := withTrace(record("r4", 40), "ci", "ci3", "succeeded", 1, 2, 3, 4, 5)
	local.Build.CacheExports = []report.CacheRef{{Type: "local"}}
	q.CacheImports = []report.CacheRef{{Type: "local"}}
	if sel := SelectBaseline([]*fingerprint.Fingerprint{local}, q); sel.TiedBy != "" {
		t.Errorf("local caches tied: %q", sel.TiedBy)
	}
}

func TestBaselineUntiedIsPossible(t *testing.T) {
	cands := []*fingerprint.Fingerprint{
		withTrace(record("r1", 10), "ci", "ci0", "succeeded", 1, 2, 3, 4, 5),
		withTrace(record("r2", 20), "ci", "ci0", "succeeded", 1, 2, 3, 4, 5),
	}
	sel := SelectBaseline(cands, query())
	if baselineID(sel) != "r2" || sel.TiedBy != "" {
		t.Fatalf("baseline = %s tied by %q, want r2 untied", baselineID(sel), sel.TiedBy)
	}
	if len(sel.Notices) != 1 || sel.Notices[0].Kind != report.NoticeBaselineNotTied || sel.Notices[0].Message == "" {
		t.Fatalf("notices = %+v, want one baseline-not-tied", sel.Notices)
	}
}

func TestBaselineSkipsOtherKeyID(t *testing.T) {
	other := withTrace(record("r2", 20), "default", "default", "succeeded", 1, 2, 3, 4, 5)
	other.DigestKey.ID = "k1:ffffffffffffffff"
	mine := withTrace(record("r1", 10), "default", "default", "succeeded", 1, 2, 3, 4, 5)
	sel := SelectBaseline([]*fingerprint.Fingerprint{other, mine}, query())
	if baselineID(sel) != "r1" || sel.TiedBy != report.TiedBySameBuilder {
		t.Fatalf("baseline = %s tied by %q, want r1", baselineID(sel), sel.TiedBy)
	}
	if !hasNotice(sel, report.NoticeStoreRecordSkipped) {
		t.Errorf("notices = %+v, want store-record-skipped", sel.Notices)
	}
	if sel := SelectBaseline([]*fingerprint.Fingerprint{other}, query()); sel.Baseline != nil {
		t.Errorf("baseline from another digest key: %s", baselineID(sel))
	}
}

func TestBaselineNone(t *testing.T) {
	for name, cands := range map[string][]*fingerprint.Fingerprint{
		"empty":     nil,
		"nil entry": {nil},
		// Completed at or after the current build started.
		"not before start": {
			withTrace(record("r1", 60), "default", "default", "succeeded", 1, 2, 3, 4, 5),
			withTrace(record("r2", 90), "default", "default", "succeeded", 1, 2, 3, 4, 5),
		},
	} {
		t.Run(name, func(t *testing.T) {
			sel := SelectBaseline(cands, query())
			if sel.Baseline != nil || sel.TiedBy != "" || len(sel.Notices) != 0 {
				t.Fatalf("selection = %s %q %+v, want none", baselineID(sel), sel.TiedBy, sel.Notices)
			}
		})
	}
}

func TestBaselineTieBreak(t *testing.T) {
	a := withTrace(record("20261208T100000Z-aaaa", 10), "default", "default", "succeeded", 1, 2, 3, 4, 5)
	b := withTrace(record("20261208T100000Z-bbbb", 10), "default", "default", "succeeded", 1, 2, 3, 4, 5)
	for _, order := range [][]*fingerprint.Fingerprint{{a, b}, {b, a}} {
		if sel := SelectBaseline(order, query()); baselineID(sel) != b.ID {
			t.Fatalf("baseline = %s, want %s", baselineID(sel), b.ID)
		}
	}
}

func TestSelectBaselineDoesNotReorderInput(t *testing.T) {
	a := record("r1", 10)
	b := record("r2", 20)
	in := []*fingerprint.Fingerprint{a, b}
	SelectBaseline(in, query())
	if in[0] != a || in[1] != b {
		t.Error("SelectBaseline reordered its input")
	}
}
