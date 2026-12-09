package trace

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"path"
	"slices"
	"strings"
	"testing"
)

func rootSteps(rs []Root) []int {
	out := make([]int, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.Step)
	}
	return out
}

func TestRootsParallelStages(t *testing.T) {
	for _, c := range []string{"mstage-docker", "mstage-dc"} {
		t.Run(c, func(t *testing.T) {
			plan := fixturePlan(t, "mstage", fixtureOptions(t, c+"/b1.cmdline"))
			raw := readFixture(t, c+"/b1.rawjson")
			lines := bytes.Split(bytes.TrimSpace(raw), []byte("\n"))
			for i := range 5 {
				if i > 0 {
					r := rand.New(rand.NewPCG(uint64(i), 7))
					r.Shuffle(len(lines), func(a, b int) { lines[a], lines[b] = lines[b], lines[a] })
				}
				tr, err := ParseStream(bytes.NewReader(bytes.Join(lines, []byte("\n"))), SourceRawJSON)
				if err != nil {
					t.Fatal(err)
				}
				for name, prov := range map[string]*Provenance{"provenance": decodeProvenanceFixture(t, c+"/b1.provenance.json"), "name": nil} {
					m := Map(tr, plan, prov)
					// The baseline build ran COPY a.txt (stage base) and
					// COPY b.txt (stage deps) in parallel: both are roots.
					roots := MissRoots(tr, m)
					if got := rootSteps(roots); !slices.Equal(got, []int{3, 7}) {
						t.Errorf("shuffle %d, %s: roots = %v, want [3 7]", i, name, got)
					}
					for _, r := range roots {
						if !slices.Contains(m.Vertices[r.Digest], r.Step) {
							t.Errorf("root %+v: digest not mapped to the step", r)
						}
					}
				}
			}
		})
	}
}

func TestRootsSingleChangedStage(t *testing.T) {
	for _, c := range []string{"mstage-docker", "mstage-dc", "mstage-bk0270"} {
		t.Run(c, func(t *testing.T) {
			tr := parseFixture(t, c+"/b2.rawjson", SourceRawJSON)
			plan := fixturePlan(t, "mstage", fixtureOptions(t, c+"/b2.cmdline"))
			m := Map(tr, plan, decodeProvenanceFixture(t, c+"/b2.provenance.json"))
			// b.txt changed: COPY b.txt is the only root; the final stage's
			// misses follow from it.
			if got := rootSteps(MissRoots(tr, m)); !slices.Equal(got, []int{7}) {
				t.Errorf("roots = %v, want [7]", got)
			}
		})
	}
}

func TestRootsIgnoreCanceledSiblings(t *testing.T) {
	tr := parseFixture(t, "fail-docker/b1.rawjson", SourceRawJSON)
	plan := fixturePlan(t, "fail", fixtureOptions(t, "fail-docker/b1.cmdline"))
	m := Map(tr, plan, nil)

	// The capture is the first build of the fail context: COPY a.txt (step
	// 4) ran. The canceled RUN of stage ok (step 2) is not cached either, but
	// it is not a root.
	if got := rootSteps(MissRoots(tr, m)); !slices.Equal(got, []int{4}) {
		t.Errorf("roots = %v, want [4]", got)
	}

	// With COPY a.txt cached, only the failing RUN is a root.
	copyA := vertexByName(t, tr, "[bad 2/3] COPY a.txt /")
	copyA.Cached = true
	if got := rootSteps(MissRoots(tr, m)); !slices.Equal(got, []int{5}) {
		t.Errorf("roots with COPY cached = %v, want [5]", got)
	}
}

func TestRootsIgnoreCacheImportVertices(t *testing.T) {
	// Expected roots per capture: a fresh builder that imported no usable
	// cache re-runs both WORKDIRs; a docker-driver build whose import failed
	// still finds the earlier local results.
	want := map[string][]int{
		"corrupt-index-local":        {2, 6},
		"docker-corrupt-index-local": {},
		"docker-missing-local":       {},
		"docker-missing-registry":    {},
		"docker-present-local":       {},
		"docker-present-registry":    {},
		"missing-blobs-local":        {2, 6},
		"missing-local":              {2, 6},
		"missing-registry":           {2, 6},
		"present-local":              {},
		"present-registry":           {},
	}
	for name, wantRoots := range want {
		t.Run(name, func(t *testing.T) {
			tr := parseFixture(t, "cacheimport/"+name+".rawjson", SourceRawJSON)
			plan := fixturePlan(t, "mstage", fixtureOptions(t, "cacheimport/"+name+".cmdline"))
			m := Map(tr, plan, nil)
			if m.Unmapped != 0 {
				t.Errorf("Unmapped = %d", m.Unmapped)
			}
			roots := MissRoots(tr, m)
			if got := rootSteps(roots); !slices.Equal(got, wantRoots) {
				t.Errorf("roots = %v, want %v", got, wantRoots)
			}
			for _, r := range roots {
				if n := tr.Vertices[r.Digest].Name(); strings.HasPrefix(n, "importing cache") || strings.HasPrefix(n, "exporting cache") {
					t.Errorf("cache vertex %q is a root", n)
				}
			}
		})
	}
}

func TestRootsHitIsEmpty(t *testing.T) {
	tr := parseFixture(t, "nochange-docker/b3.rawjson", SourceRawJSON)
	plan := fixturePlan(t, "mstage", fixtureOptions(t, "mstage-docker/b2.cmdline"))
	m := Map(tr, plan, nil)
	if m.Unmapped != 0 || len(m.Steps) != 11 {
		t.Fatalf("mapping: %d steps, %d unmapped", len(m.Steps), m.Unmapped)
	}
	if roots := MissRoots(tr, m); len(roots) != 0 {
		t.Errorf("roots = %v, want none", rootSteps(roots))
	}
	for _, s := range m.Steps {
		if !s.Cached {
			t.Errorf("step %d not cached", s.Step)
		}
	}
}

func TestRootsSkipUnmappedVertices(t *testing.T) {
	tr := parseFixture(t, "mstage-docker/b2.rawjson", SourceRawJSON)
	plan := fixturePlan(t, "mstage", fixtureOptions(t, "mstage-docker/b2.cmdline"))
	m := Map(tr, plan, nil)
	copyB := vertexByName(t, tr, "[deps 3/4] COPY b.txt ./")
	delete(m.Vertices, copyB.Digest)
	if roots := MissRoots(tr, m); len(roots) != 0 {
		t.Errorf("roots = %v, want none: the only root is unmapped", rootSteps(roots))
	}
}

func TestCacheImportsClassified(t *testing.T) {
	want := map[string][]ImportStatus{
		"corrupt-index-local":        {{Kind: ImportFailed, Type: "local"}},
		"docker-corrupt-index-local": {{Kind: ImportFailed, Type: "local"}},
		"docker-missing-local":       {{Kind: ImportMissing, Type: "local"}},
		"docker-missing-registry":    {{Kind: ImportFailed, Type: "registry"}},
		"docker-present-local":       {{Kind: ImportPresent, Type: "local"}},
		"docker-present-registry":    {{Kind: ImportPresent, Type: "registry"}},
		"docker-export-local":        {},
		"export":                     {},
		"missing-blobs-local":        {{Kind: ImportMissing, Type: "local"}},
		"missing-local":              {{Kind: ImportMissing, Type: "local"}},
		"missing-registry":           {{Kind: ImportFailed, Type: "registry"}},
		"present-local":              {{Kind: ImportPresent, Type: "local"}},
		"present-registry":           {{Kind: ImportPresent, Type: "registry"}},
	}
	for name, w := range want {
		t.Run(name, func(t *testing.T) {
			tr := parseFixture(t, path.Join("cacheimport", name+".rawjson"), SourceRawJSON)
			got := CacheImports(tr)
			if got == nil || !slices.Equal(got, w) {
				t.Errorf("CacheImports = %+v, want %+v", got, w)
			}
			b, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			for _, out := range []string{fmt.Sprintf("%+v %#v", got, got), string(b)} {
				for _, src := range []string{"/cache/", "localhost", "local:1", "cb/cache", "does-not-exist"} {
					if strings.Contains(out, src) {
						t.Errorf("output contains source %q: %s", src, out)
					}
				}
			}
		})
	}
}

func TestCacheImportTypes(t *testing.T) {
	lines := []string{
		`{"vertexes":[{"digest":"sha256:1","name":"importing cache manifest from gha:12345"}]}`,
		`{"vertexes":[{"digest":"sha256:2","name":"importing cache manifest from s3:bucket/x","error":"boom"}]}`,
		`{"vertexes":[{"digest":"sha256:3","name":"importing cache manifest from registry.example:443/team/cache:main"}]}`,
		`WARNING: remote cache import at somewhere skipped: whatever`,
		`WARNING: something else entirely`,
	}
	tr, err := ParseStream(strings.NewReader(strings.Join(lines, "\n")), SourceRawJSON)
	if err != nil {
		t.Fatal(err)
	}
	want := []ImportStatus{
		{Kind: ImportPresent, Type: "gha"},
		{Kind: ImportFailed, Type: "s3"},
		{Kind: ImportPresent, Type: "registry"},
		{Kind: ImportMissing, Type: "remote"},
	}
	if got := CacheImports(tr); !slices.Equal(got, want) {
		t.Errorf("CacheImports = %+v, want %+v", got, want)
	}
}

func TestRootsSkipStepsThatNeverStarted(t *testing.T) {
	tr := parseFixture(t, "mstage-docker/b2.rawjson", SourceRawJSON)
	plan := fixturePlan(t, "mstage", fixtureOptions(t, "mstage-docker/b2.cmdline"))
	m := Map(tr, plan, nil)
	// A step a failed build never reached has no cache status of its own.
	copyB := vertexByName(t, tr, "[deps 3/4] COPY b.txt ./")
	copyB.Started, copyB.Completed = nil, nil
	if roots := MissRoots(tr, m); len(roots) != 0 {
		t.Errorf("roots = %v, want none", rootSteps(roots))
	}
}
