package trace

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func parseFixture(t *testing.T, path, source string) *BuildTrace {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	tr, err := ParseStream(f, source)
	if err != nil {
		t.Fatalf("ParseStream(%s): %v", path, err)
	}
	return tr
}

// historyCounts reads NumCachedSteps and NumTotalSteps from a recorded
// history record as plain JSON.
func historyCounts(t *testing.T, path string) (cached, total int) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	var h struct{ NumCachedSteps, NumTotalSteps int }
	if err := json.Unmarshal(b, &h); err != nil {
		t.Fatal(err)
	}
	return h.NumCachedSteps, h.NumTotalSteps
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	ts, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

func vertexByName(t *testing.T, tr *BuildTrace, name string) *Vertex {
	t.Helper()
	var found *Vertex
	for _, d := range tr.Order {
		if v := tr.Vertices[d]; v.Name() == name {
			if found != nil {
				t.Fatalf("two vertices named %q", name)
			}
			found = v
		}
	}
	if found == nil {
		t.Fatalf("no vertex named %q", name)
	}
	return found
}

func TestParseMergesByDigest(t *testing.T) {
	tr := parseFixture(t, "mstage-docker/b2.rawjson", "rawjson")
	if tr.Source != "rawjson" {
		t.Errorf("Source = %q, want rawjson", tr.Source)
	}
	// 14 build vertices plus "resolving provenance for metadata file".
	if len(tr.Vertices) != 15 || len(tr.Order) != 15 {
		t.Fatalf("len(Vertices) = %d, len(Order) = %d, want 15", len(tr.Vertices), len(tr.Order))
	}
	seen := map[string]bool{}
	for _, d := range tr.Order {
		if seen[d] || tr.Vertices[d] == nil || tr.Vertices[d].Digest != d {
			t.Fatalf("Order entry %s is duplicated or not in Vertices", d)
		}
		seen[d] = true
	}
	if first := tr.Vertices[tr.Order[0]]; first.Name() != "[internal] load build definition from Dockerfile" {
		t.Errorf("first vertex = %q, want the build definition", first.Name())
	}

	// The build definition vertex is reported started three times and
	// completed twice: the merged vertex spans the earliest start and the
	// latest completion.
	v := vertexByName(t, tr, "[internal] load build definition from Dockerfile")
	if v.Started == nil || !v.Started.Equal(mustTime(t, "2026-12-08T22:41:19.965231581Z")) {
		t.Errorf("Started = %v, want the earliest start", v.Started)
	}
	if v.Completed == nil || !v.Completed.Equal(mustTime(t, "2026-12-08T22:41:19.969087354Z")) {
		t.Errorf("Completed = %v, want the latest completion", v.Completed)
	}

	// Inputs arrive with the first update only and survive later updates.
	run := vertexByName(t, tr, "[base 4/4] RUN cat a.txt > a.out")
	if len(run.Inputs) != 1 || !run.Cached {
		t.Errorf("[base 4/4]: Inputs = %v, Cached = %v; want one input, cached", run.Inputs, run.Cached)
	}
	miss := vertexByName(t, tr, "[deps 3/4] COPY b.txt ./")
	if miss.Cached || miss.Failed || miss.Canceled {
		t.Errorf("[deps 3/4]: Cached = %v, Failed = %v, Canceled = %v; want a plain miss", miss.Cached, miss.Failed, miss.Canceled)
	}

	if tr.Started == nil || !tr.Started.Equal(mustTime(t, "2026-12-08T22:41:19.965231581Z")) {
		t.Errorf("trace Started = %v, want the earliest vertex start", tr.Started)
	}
	if tr.Completed == nil || !tr.Completed.Equal(mustTime(t, "2026-12-08T22:41:20.273521789Z")) {
		t.Errorf("trace Completed = %v, want the latest vertex completion", tr.Completed)
	}
	if len(tr.Warnings) != 0 {
		t.Errorf("Warnings = %d lines, want none", len(tr.Warnings))
	}
}

// TestParseStartedIgnoresReplayedCachedVertex: on the docker driver
// BuildKit can replay a vertex that an earlier build ran (here the FROM of
// a shared base image) with that build's timestamps, first uncached and then
// cached. The build starts with its first vertex that was not cached, not
// with the replayed start; otherwise the earlier build would look as if it
// completed after this one started.
func TestParseStartedIgnoresReplayedCachedVertex(t *testing.T) {
	stream := strings.Join([]string{
		`{"vertexes":[{"digest":"sha256:def","name":"[internal] load build definition from Dockerfile","started":"2026-12-10T02:19:01.443773675Z","completed":"2026-12-10T02:19:01.446352863Z"}]}`,
		`{"vertexes":[{"digest":"sha256:from","name":"[1/2] FROM docker.io/library/busybox:1.37","started":"2026-12-10T02:19:00.671412036Z","completed":"2026-12-10T02:19:00.679442309Z"}]}`,
		`{"vertexes":[{"digest":"sha256:from","name":"[1/2] FROM docker.io/library/busybox:1.37","started":"2026-12-10T02:19:00.679546924Z","completed":"2026-12-10T02:19:00.679557169Z","cached":true}]}`,
		`{"vertexes":[{"digest":"sha256:copy","inputs":["sha256:from"],"name":"[2/2] COPY app/ /app/","started":"2026-12-10T02:19:01.462806966Z","completed":"2026-12-10T02:19:01.467331807Z"}]}`,
	}, "\n")
	tr, err := ParseStream(strings.NewReader(stream), SourceRawJSON)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Started == nil || !tr.Started.Equal(mustTime(t, "2026-12-10T02:19:01.443773675Z")) {
		t.Errorf("trace Started = %v, want the earliest start of a vertex that was not cached", tr.Started)
	}
	if tr.Completed == nil || !tr.Completed.Equal(mustTime(t, "2026-12-10T02:19:01.467331807Z")) {
		t.Errorf("trace Completed = %v, want the latest vertex completion", tr.Completed)
	}
}

// TestParseStartedAllCached: a trace whose vertices were all cached starts
// with its earliest vertex start.
func TestParseStartedAllCached(t *testing.T) {
	stream := strings.Join([]string{
		`{"vertexes":[{"digest":"sha256:a","name":"a","started":"2026-12-10T02:19:01.5Z","completed":"2026-12-10T02:19:01.6Z","cached":true}]}`,
		`{"vertexes":[{"digest":"sha256:b","name":"b","started":"2026-12-10T02:19:01.4Z","completed":"2026-12-10T02:19:01.45Z","cached":true}]}`,
	}, "\n")
	tr, err := ParseStream(strings.NewReader(stream), SourceRawJSON)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Started == nil || !tr.Started.Equal(mustTime(t, "2026-12-10T02:19:01.4Z")) {
		t.Errorf("trace Started = %v, want the earliest vertex start", tr.Started)
	}
}

// TestParseCachedCountMatchesHistory checks every recorded live stream against
// the NumCachedSteps of its history record.
func TestParseCachedCountMatchesHistory(t *testing.T) {
	histories, err := filepath.Glob(filepath.Join("testdata", "*", "b?.history.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(histories) < 10 {
		t.Fatalf("found %d history records, want the recorded fixtures", len(histories))
	}
	for _, h := range histories {
		rel := filepath.ToSlash(strings.TrimPrefix(h, "testdata"+string(filepath.Separator)))
		t.Run(rel, func(t *testing.T) {
			wantCached, _ := historyCounts(t, rel)
			tr := parseFixture(t, strings.TrimSuffix(rel, ".history.json")+".rawjson", "rawjson")
			got := 0
			for _, v := range tr.Vertices {
				if v.Cached {
					got++
				}
			}
			if got != wantCached {
				t.Errorf("cached vertices = %d, history NumCachedSteps = %d", got, wantCached)
			}
		})
	}
}

func TestParseSkipsNonJSONLines(t *testing.T) {
	tr := parseFixture(t, "fail-docker/b1.rawjson", "rawjson")
	want := []string{
		"Dockerfile:6",
		"--------------------",
		"   4 |     FROM busybox:1.37 AS bad",
		"   5 |     COPY a.txt /",
		"   6 | >>> RUN echo failing && exit 3",
		"   7 |     ",
		"   8 |     FROM ok",
		"--------------------",
		`ERROR: failed to build: failed to solve: process "/bin/sh -c echo failing && exit 3" did not complete successfully: exit code: 3`,
	}
	if !slices.Equal(tr.Warnings, want) {
		t.Errorf("Warnings =\n%q\nwant\n%q", tr.Warnings, want)
	}
	if len(tr.Vertices) == 0 {
		t.Error("no vertices parsed around the non-JSON lines")
	}
}

func TestParseCanceledSiblings(t *testing.T) {
	for _, path := range []string{"fail-docker/b1.rawjson", "fail-docker/b1.historylogs.rawjson"} {
		t.Run(path, func(t *testing.T) {
			tr := parseFixture(t, path, "rawjson")
			var failed, canceled []string
			for _, d := range tr.Order {
				v := tr.Vertices[d]
				if v.Failed {
					failed = append(failed, v.Name())
				}
				if v.Canceled {
					canceled = append(canceled, v.Name())
					if !v.Failed {
						t.Errorf("%q is canceled but not failed", v.Name())
					}
				}
			}
			slices.Sort(failed)
			wantFailed := []string{"[bad 3/3] RUN echo failing && exit 3", "[ok 2/2] RUN sleep 1 && echo fine > /ok"}
			if !slices.Equal(failed, wantFailed) {
				t.Errorf("failed = %q, want %q", failed, wantFailed)
			}
			if want := []string{"[ok 2/2] RUN sleep 1 && echo fine > /ok"}; !slices.Equal(canceled, want) {
				t.Errorf("canceled = %q, want %q", canceled, want)
			}
		})
	}
}

func TestVertexFormatHidesName(t *testing.T) {
	tr := parseFixture(t, "mstage-docker/b2.rawjson", "rawjson")
	v := vertexByName(t, tr, `[final 3/3] RUN echo "synthetic-1" | wc -c > arg.len && cat c.txt`)
	failTr := parseFixture(t, "fail-docker/b1.rawjson", "rawjson")
	failed := vertexByName(t, failTr, "[bad 3/3] RUN echo failing && exit 3")

	p := NewParser("rawjson")
	ev := p.Line([]byte(`{"vertexes":[{"digest":"sha256:aa","name":"RUN echo synthetic-1"}],` +
		`"statuses":[{"id":"synthetic-1","vertex":"sha256:aa","name":"synthetic-1"}],` +
		`"logs":[{"vertex":"sha256:aa","stream":1,"data":"c3ludGhldGljLTE="}]}`))
	warn := p.Line([]byte("WARNING: synthetic-1"))

	out := fmt.Sprintf("%v %+v %#v %s %v %+v %#v %v %+v %#v %v %#v %v %+v",
		v, *v, v, v, failed, *failed, tr, tr, *tr, failTr, ev, ev, warn, p.Trace())
	for _, leak := range []string{"synthetic-1", "wc -c", "echo failing", "exit code", "Dockerfile:6", "ERROR:"} {
		if strings.Contains(out, leak) {
			t.Errorf("formatted trace contains %q:\n%s", leak, out)
		}
	}
	if !strings.Contains(out, v.Digest) {
		t.Errorf("formatted vertex lacks its digest %s", v.Digest)
	}
	if ev.Statuses[0].Name() != "synthetic-1" || string(ev.Logs[0].Data) != "synthetic-1" || warn.Warning != "WARNING: synthetic-1" {
		t.Error("event fields are not available in memory")
	}
}

func TestParserLineEvents(t *testing.T) {
	p := NewParser("rawjson")
	if ev := p.Line([]byte("  \r\n")); ev.Warning != "" || len(ev.Vertexes) != 0 {
		t.Errorf("blank line: %+v, want an empty event", ev)
	}
	ev := p.Line([]byte(`{"vertexes":[{"digest":"sha256:a","name":"x","started":"2026-01-01T00:00:00Z"}],"unknown":1}` + "\n"))
	if len(ev.Vertexes) != 1 || ev.Vertexes[0].Digest != "sha256:a" || ev.Warning != "" {
		t.Fatalf("JSON line: %+v", ev)
	}
	ev2 := p.Line([]byte(`{"vertexes":[{"digest":"sha256:a","cached":true,"completed":"2026-01-01T00:00:01Z"}]}`))
	if ev2.Vertexes[0] != ev.Vertexes[0] {
		t.Error("updates for one digest return different vertices")
	}
	if v := ev2.Vertexes[0]; !v.Cached || v.Name() != "x" || v.Started == nil || v.Completed == nil {
		t.Errorf("merged vertex lost fields: cached %v name %q started %v completed %v", v.Cached, v.Name(), v.Started, v.Completed)
	}
	for _, line := range []string{"not json", "[1,2]", `{"vertexes":5}`, "{"} {
		if ev := p.Line([]byte(line + "\r\n")); ev.Warning != line {
			t.Errorf("Line(%q).Warning = %q, want the line", line, ev.Warning)
		}
	}
	tr := p.Trace()
	if len(tr.Warnings) != 4 || len(tr.Order) != 1 {
		t.Errorf("Trace: %d warnings, %d vertices; want 4 and 1", len(tr.Warnings), len(tr.Order))
	}
}

func TestParseStreamLineLimit(t *testing.T) {
	long := `{"vertexes":[{"digest":"sha256:a","name":"` + strings.Repeat("x", maxLineBytes) + `"}]}`
	if _, err := ParseStream(strings.NewReader(long), "rawjson"); err == nil {
		t.Error("ParseStream accepted a line over the limit")
	}
	ok := `{"vertexes":[{"digest":"sha256:a","name":"` + strings.Repeat("x", 1<<20) + `"}]}`
	tr, err := ParseStream(strings.NewReader(ok+"\nWARNING: tail"), "rawjson")
	if err != nil || len(tr.Order) != 1 || len(tr.Warnings) != 1 {
		t.Errorf("ParseStream(1 MiB line): %v, %+v", err, tr)
	}
}

func TestTraceStartedIgnoresSharedImageSource(t *testing.T) {
	// With the docker driver an image source vertex shared with an earlier
	// build is reported with that build's start time. Every build loads its
	// definition before any FROM, so a FROM vertex never starts a build.
	stream := `{"vertexes":[{"digest":"sha256:def","name":"[internal] load build definition from Dockerfile","started":"2026-12-10T02:19:02.300000000Z","completed":"2026-12-10T02:19:02.310000000Z"}]}
{"vertexes":[{"digest":"sha256:from","name":"[1/5] FROM docker.io/library/busybox:1.37","started":"2026-12-10T02:19:00.671015170Z","completed":"2026-12-10T02:19:00.679045443Z"}]}
{"vertexes":[{"digest":"sha256:from","name":"[1/5] FROM docker.io/library/busybox:1.37","started":"2026-12-10T02:19:00.679150058Z","completed":"2026-12-10T02:19:00.679160303Z","cached":true}]}
{"vertexes":[{"digest":"sha256:run","inputs":["sha256:from"],"name":"[2/5] RUN echo hi","started":"2026-12-10T02:19:02.320000000Z","completed":"2026-12-10T02:19:02.500000000Z"}]}
`
	tr, err := ParseStream(strings.NewReader(stream), SourceRawJSON)
	if err != nil {
		t.Fatal(err)
	}
	if want := mustTime(t, "2026-12-10T02:19:02.3Z"); tr.Started == nil || !tr.Started.Equal(want) {
		t.Errorf("trace Started = %v, want %v (the build definition, not the shared FROM)", tr.Started, want)
	}
	if want := mustTime(t, "2026-12-10T02:19:02.5Z"); tr.Completed == nil || !tr.Completed.Equal(want) {
		t.Errorf("trace Completed = %v, want %v", tr.Completed, want)
	}

	only := `{"vertexes":[{"digest":"sha256:from","name":"[1/1] FROM docker.io/library/busybox:1.37","started":"2026-12-10T02:19:00.671015170Z","completed":"2026-12-10T02:19:00.679045443Z"}]}
`
	tr, err = ParseStream(strings.NewReader(only), SourceRawJSON)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Started == nil {
		t.Error("trace Started = nil, want the FROM start when no other vertex started")
	}
}
