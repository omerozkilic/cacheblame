package trace

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDecodeHistoryFixtures(t *testing.T) {
	const v1 = "https://slsa.dev/provenance/v1"
	cases := []struct {
		path string
		want HistoryRecord
	}{
		{"mstage-docker/b2.history.json", HistoryRecord{
			Ref: "unwwf3ofnu0lhow3ipz5psh1n", Name: "mstage-docker", Status: "completed",
			LocalPath: "ctx/mstage-docker", Dockerfile: "Dockerfile",
			ProvenanceDigest: "sha256:e86e825a279cd33a82cff76d0e8296d3ae9292655894e1c52d9479f4b6bfce7f",
			ProvenanceType:   v1, NumCachedSteps: 4, NumTotalSteps: 14,
		}},
		{"target386-docker/b1.history.json", HistoryRecord{
			Ref: "k6t07qh8h96him7hcum00v9q4", Name: "target386-docker (deps)", Status: "completed",
			Target: "deps", Platform: "linux/386", LocalPath: "ctx/target386-docker", Dockerfile: "Dockerfile",
			ProvenanceDigest: "sha256:5f7df9d4248d46d72094f2a784d6cff267197c529eedfd00acf6c85ced111edd",
			ProvenanceType:   v1, NumCachedSteps: 0, NumTotalSteps: 8,
		}},
		{"fail-docker/b1.history.json", HistoryRecord{
			Ref: "ptnme9jq903mw91obpe9124o1", Name: "fail-docker", Status: "failed", Failed: true,
			LocalPath: "ctx/fail-docker", Dockerfile: "Dockerfile", NumCachedSteps: 1, NumTotalSteps: 9,
		}},
		{"mstage-bk0270/b2.history.json", HistoryRecord{
			Ref: "mgx3fsjva5jrb1xp5w2pmchkn", Name: "mstage-bk0270", Status: "completed",
			LocalPath: "ctx/mstage-bk0270", Dockerfile: "Dockerfile", NamedContexts: []string{"busybox:1.37"},
			ProvenanceDigest: "sha256:6d387a1f075364d5ab95562779ed395dd3dfa2a98d86459f2c893ee54138606f",
			ProvenanceType:   "https://slsa.dev/provenance/v0.2", NumCachedSteps: 4, NumTotalSteps: 14,
		}},
		{"cacheimport/docker-present-registry.history.json", HistoryRecord{
			Ref: "t8vl8ry1gzs2z2my1051z9n6k", Name: "cacheimport", Status: "completed",
			LocalPath: "ctx/cacheimport", Dockerfile: "Dockerfile",
			CacheImports:     []string{"type=registry,ref=localhost:5000/cb/cache:main"},
			ProvenanceDigest: "sha256:743656d8a26f602a1b8e5c34a4e0e8c3c3888ff7ae94526b2ce58a33093fe949",
			ProvenanceType:   v1, NumCachedSteps: 9, NumTotalSteps: 15,
		}},
	}
	for _, c := range cases {
		t.Run(c.path, func(t *testing.T) {
			h, err := DecodeHistory(readFixture(t, c.path))
			if err != nil {
				t.Fatal(err)
			}
			got, want := *h, c.want
			if got.Ref != want.Ref || got.Name != want.Name || got.Status != want.Status || got.Failed != want.Failed {
				t.Errorf("ref/name/status/failed = %q/%q/%q/%v, want %q/%q/%q/%v",
					got.Ref, got.Name, got.Status, got.Failed, want.Ref, want.Name, want.Status, want.Failed)
			}
			if got.Target != want.Target || got.Platform != want.Platform {
				t.Errorf("target/platform = %q/%q, want %q/%q", got.Target, got.Platform, want.Target, want.Platform)
			}
			if got.LocalPath != want.LocalPath || got.Dockerfile != want.Dockerfile {
				t.Errorf("local path/dockerfile = %q/%q, want %q/%q", got.LocalPath, got.Dockerfile, want.LocalPath, want.Dockerfile)
			}
			if !slices.Equal(got.NamedContexts, want.NamedContexts) || !slices.Equal(got.CacheImports, want.CacheImports) {
				t.Errorf("named contexts/cache imports = %q/%q, want %q/%q",
					got.NamedContexts, got.CacheImports, want.NamedContexts, want.CacheImports)
			}
			if got.ProvenanceDigest != want.ProvenanceDigest || got.ProvenanceType != want.ProvenanceType {
				t.Errorf("provenance = %q %q, want %q %q", got.ProvenanceDigest, got.ProvenanceType, want.ProvenanceDigest, want.ProvenanceType)
			}
			if got.NumCachedSteps != want.NumCachedSteps || got.NumTotalSteps != want.NumTotalSteps {
				t.Errorf("steps = %d/%d, want %d/%d", got.NumCachedSteps, got.NumTotalSteps, want.NumCachedSteps, want.NumTotalSteps)
			}
			if got.StartedAt == nil || got.CompletedAt == nil || got.CompletedAt.Before(*got.StartedAt) {
				t.Errorf("started/completed = %v/%v", got.StartedAt, got.CompletedAt)
			}
			wantNames, wantValues := []string{"CB_ARG"}, map[string]string{"CB_ARG": syntheticArg}
			if want.Failed { // BuildKit records no build args for this failed build
				wantNames, wantValues = []string{}, map[string]string{}
			}
			if !slices.Equal(got.BuildArgNames(), wantNames) {
				t.Errorf("BuildArgNames() = %q, want %q", got.BuildArgNames(), wantNames)
			}
			if v := got.BuildArgValues(); !maps.Equal(v, wantValues) {
				t.Errorf("BuildArgValues() has %d entries, want %d", len(v), len(wantValues))
			}
		})
	}
}

func TestDecodeHistoryErrors(t *testing.T) {
	for _, in := range []string{``, `[]`, `{"Name":"x"}`, `{"Ref":`} {
		if _, err := DecodeHistory([]byte(in)); err == nil {
			t.Errorf("DecodeHistory(%q) = nil error", in)
		}
	}
}

func TestDecodeHistoryCacheImportForms(t *testing.T) {
	in := `{"Ref":"r","Config":{"RestRaw":[{"Name":"cache-imports","Value":` +
		`"[{\"Type\":\"local\",\"Attrs\":{\"src\":\"/cache/a,b\",\"digest\":\"sha256:1\"}},{\"Type\":\"gha\",\"Attrs\":{\"scope\":\"main\"}}]"}]}}`
	h, err := DecodeHistory([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{`type=local,digest=sha256:1,"src=/cache/a,b"`, "type=gha,scope=main"}
	if !slices.Equal(h.CacheImports, want) {
		t.Errorf("CacheImports = %q, want %q", h.CacheImports, want)
	}
}

func TestBuildArgValuesIsACopy(t *testing.T) {
	h, err := DecodeHistory(readFixture(t, "mstage-docker/b2.history.json"))
	if err != nil {
		t.Fatal(err)
	}
	h.BuildArgValues()["CB_ARG"] = "changed"
	if h.BuildArgValues()["CB_ARG"] != syntheticArg {
		t.Error("BuildArgValues() returned the record's own map")
	}
}

func TestHistoryFormatHidesArgs(t *testing.T) {
	h, err := DecodeHistory(readFixture(t, "mstage-docker/b2.history.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		fmt.Sprintf("%v %+v %#v %s", h, h, h, h),
		fmt.Sprintf("%v %+v %#v %s", *h, *h, *h, *h),
		fmt.Sprint([]*HistoryRecord{h}, []HistoryRecord{*h}),
	} {
		if strings.Contains(s, syntheticArg) {
			t.Fatalf("formatted record contains the build-arg value: %s", s)
		}
		if !strings.Contains(s, h.Ref) {
			t.Errorf("formatted record lacks the ref: %s", s)
		}
	}
}

// TestReplayParsesLikeLive checks that a `history logs --progress=rawjson`
// replay yields the same vertices, cached flags and inputs as the live stream
// of the same build. The live streams were captured with metadata provenance
// enabled, so they carry one extra "resolving provenance" vertex.
func TestReplayParsesLikeLive(t *testing.T) {
	replays, err := filepath.Glob(filepath.Join("testdata", "*", "b?.historylogs.rawjson"))
	if err != nil {
		t.Fatal(err)
	}
	if len(replays) < 10 {
		t.Fatalf("found %d replays, want the recorded fixtures", len(replays))
	}
	for _, r := range replays {
		rel := filepath.ToSlash(strings.TrimPrefix(r, "testdata"+string(filepath.Separator)))
		t.Run(rel, func(t *testing.T) {
			replay := parseFixture(t, rel, SourceHistory)
			live := parseFixture(t, strings.Replace(rel, ".historylogs", "", 1), SourceRawJSON)
			if replay.Source != "history" {
				t.Errorf("Source = %q, want history", replay.Source)
			}
			for d, lv := range live.Vertices {
				rv, ok := replay.Vertices[d]
				if !ok {
					if !strings.HasPrefix(lv.Name(), "resolving provenance") {
						t.Errorf("live vertex %q missing from the replay", lv.Name())
					}
					continue
				}
				if rv.Cached != lv.Cached || rv.Failed != lv.Failed || rv.Canceled != lv.Canceled {
					t.Errorf("%q: replay cached/failed/canceled = %v/%v/%v, live = %v/%v/%v",
						lv.Name(), rv.Cached, rv.Failed, rv.Canceled, lv.Cached, lv.Failed, lv.Canceled)
				}
				if !slices.Equal(rv.Inputs, lv.Inputs) {
					t.Errorf("%q: replay inputs %v, live %v", lv.Name(), rv.Inputs, lv.Inputs)
				}
			}
			for d, rv := range replay.Vertices {
				if _, ok := live.Vertices[d]; !ok {
					t.Errorf("replay vertex %q missing from the live stream", rv.Name())
				}
			}
		})
	}
}
