package scenario

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	const nonce = "0a1b2c3d-CB001-file-content"
	digest := "sha256:" + strings.Repeat("ab", 32)
	tests := []struct {
		name, in, want string
	}{
		{
			name: "timestamps",
			in:   `{"startedAt":"2026-12-09T22:06:21Z","createdAt":"2026-12-09T22:06:21.123456+01:00","note":"2026-12-09"}`,
			want: `{"startedAt":"<time>","createdAt":"<time>","note":"2026-12-09"}`,
		},
		{
			name: "durations",
			in:   `{"duration":"PT1M2S","wallClock":"PT0S","method":"PT0S"}`,
			want: `{"duration":"<duration>","wallClock":"<duration>","method":"PT0S"}`,
		},
		{
			name: "milliseconds",
			in:   `{"durationMs":98,"wallClockMs":80,"steps":[5,6],"step":5}`,
			want: `{"durationMs":0,"wallClockMs":0,"steps":[5,6],"step":5}`,
		},
		{
			name: "build and baseline refs and ids",
			in:   `{"build":{"ref":"b/b0/abc","fingerprint":"20261209T220621Z-f3599f50"},"baseline":{"id":"20261209T220621Z-8518419f","buildRef":"b/b0/def"},"other":{"ref":"kept","id":"kept"}}`,
			want: `{"build":{"ref":"<ref>","fingerprint":"<id>"},"baseline":{"id":"<id>","buildRef":"<ref>"},"other":{"ref":"kept","id":"kept"}}`,
		},
		{
			name: "builders",
			in:   `{"build":{"builder":{"name":"cacheblame-scenarios","node":"cacheblame-scenarios0","driver":"docker-container","buildkitVersion":"v0.35.1"}},"baseline":{"builder":{"name":"default"},"cacheSource":{"type":"builder","name":"default"}}}`,
			want: `{"build":{"builder":{"name":"<builder>","node":"<node>","driver":"<driver>","buildkitVersion":"<version>"}},"baseline":{"builder":{"name":"<builder>"},"cacheSource":{"type":"builder","name":"<builder>"}}}`,
		},
		{
			name: "registry cache source keeps its name",
			in:   `{"cacheSource":{"type":"registry","name":"example.com/app:cache"}}`,
			want: `{"cacheSource":{"type":"registry","name":"example.com/app:cache"}}`,
		},
		{
			name: "source objects",
			in:   `{"inputs":{"source":{"vcs":"git","commit":"0123abc","dirty":true}},"trace":{"source":"rawjson"}}`,
			want: `{"inputs":{"source":{"vcs":"<vcs>"}},"trace":{"source":"rawjson"}}`,
		},
		{
			name: "nonce",
			in:   `{"instruction":"RUN echo ` + nonce + `","list":["x ` + nonce + ` ` + nonce + `"]}`,
			want: `{"instruction":"RUN echo @NONCE@","list":["x @NONCE@ @NONCE@"]}`,
		},
		{
			name: "digests",
			in:   `{"summary":"FROM busybox@` + digest + ` changed","short":"sha256:abc"}`,
			want: `{"summary":"FROM busybox@sha256:<digest> changed","short":"sha256:abc"}`,
		},
		{
			name: "order, literals and nesting are kept",
			in:   `{"z":1,"a":[true,null,{"y":"s","b":2.5}],"m":{}, "e":[]}`,
			want: `{"z":1,"a":[true,null,{"y":"s","b":2.5}],"m":{},"e":[]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Normalize([]byte(tt.in), nonce)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := compact(t, got), tt.want; got != want {
				t.Errorf("Normalize\n got: %s\nwant: %s", got, want)
			}
		})
	}
}

func TestNormalizeIndents(t *testing.T) {
	got, err := Normalize([]byte(`{"a":[1,{"b":"<x>"}],"c":{},"d":[]}`), "n")
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"a\": [\n    1,\n    {\n      \"b\": \"<x>\"\n    }\n  ],\n  \"c\": {},\n  \"d\": []\n}\n"
	if string(got) != want {
		t.Errorf("Normalize = %q, want %q", got, want)
	}
}

func TestNormalizeRejectsInvalidJSON(t *testing.T) {
	for _, in := range []string{``, `{`, `{"a":1} {}`, `{"a":}`} {
		if _, err := Normalize([]byte(in), "n"); err == nil {
			t.Errorf("Normalize(%q) succeeded", in)
		}
	}
}

// compact returns data without insignificant whitespace.
func compact(t *testing.T, data []byte) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, data); err != nil {
		t.Fatal(err)
	}
	return b.String()
}
