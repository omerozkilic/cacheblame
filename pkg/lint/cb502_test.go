package lint

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/omerozkilic/cacheblame/pkg/report"
)

type cb502Evidence struct {
	Reference string `json:"reference"`
	TagKind   string `json:"tagKind"`
}

func evidence502(t *testing.T, f report.Finding) cb502Evidence {
	t.Helper()
	var ev cb502Evidence
	if err := json.Unmarshal(f.Evidence, &ev); err != nil {
		t.Fatalf("evidence %s: %v", f.Evidence, err)
	}
	return ev
}

func cb502Findings(t *testing.T, src string) []report.Finding {
	t.Helper()
	return findingsWithCode(run(t, newInput(t, src, fstest.MapFS{})), "CB502")
}

func wantPinFix(ref string) *report.Fix {
	return &report.Fix{
		Kind: report.FixPinBaseImage,
		Safe: false,
		Description: "Pin the image by digest: run docker buildx imagetools inspect " + ref +
			" --format '{{json .Manifest.Digest}}' and write the reference as image:tag@sha256:<digest>",
	}
}

func TestCB502Tiers(t *testing.T) {
	const digest = "@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	tests := []struct {
		name, src string
		sev       report.Severity // "" for no finding
		ref, tag  string
	}{
		{"no tag", "FROM alpine\n", report.SeverityWarning, "alpine", "none"},
		{"latest", "FROM alpine:latest\n", report.SeverityWarning, "alpine:latest", "latest"},
		{"registry port no tag", "FROM localhost:5000/team/app\n", report.SeverityWarning, "localhost:5000/team/app", "none"},
		{"version tag", "FROM alpine:3.24\n", report.SeverityNote, "alpine:3.24", "other"},
		{"digest", "FROM alpine:3.24" + digest + "\n", "", "", ""},
		{"digest without tag", "FROM alpine" + digest + "\n", "", "", ""},
		{"scratch", "FROM scratch\n", "", "", ""},
		{"stage reference", "FROM alpine" + digest + " AS base\nFROM base\n", "", "", ""},
		{"unresolved arg", "ARG BUILD_FROM\nFROM ${BUILD_FROM}\n", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs := cb502Findings(t, tt.src)
			if tt.sev == "" {
				if len(fs) != 0 {
					t.Fatalf("CB502 findings = %+v, want none", fs)
				}
				return
			}
			if len(fs) != 1 {
				t.Fatalf("CB502 findings = %+v, want exactly one", fs)
			}
			f := fs[0]
			if f.Severity != tt.sev || f.Confidence != report.ConfidencePossible {
				t.Errorf("severity, confidence = %q, %q, want %q, possible", f.Severity, f.Confidence, tt.sev)
			}
			if f.Title != "Unpinned base image" || f.Docs != "https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB502.md" {
				t.Errorf("title, docs = %q, %q", f.Title, f.Docs)
			}
			line := strings.Count(tt.src, "\n")
			if want := (report.Location{File: "Dockerfile", Line: line, EndLine: line}); f.Location != want {
				t.Errorf("location = %+v, want %+v", f.Location, want)
			}
			wantSummary := "FROM " + tt.ref + " is not pinned by digest; the tag can move to a new image and invalidate the cache"
			if f.Summary != wantSummary {
				t.Errorf("summary = %q, want %q", f.Summary, wantSummary)
			}
			if ev := evidence502(t, f); ev != (cb502Evidence{Reference: tt.ref, TagKind: tt.tag}) {
				t.Errorf("evidence = %+v", ev)
			}
			if !reflect.DeepEqual(f.Fix, wantPinFix(tt.ref)) {
				t.Errorf("fix = %+v, want %+v", f.Fix, wantPinFix(tt.ref))
			}
			if len(f.Related) != 0 {
				t.Errorf("related = %+v, want none", f.Related)
			}
		})
	}
}

func TestCB502CopyFromImage(t *testing.T) {
	const digest = "@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	src := "FROM golang:1.25" + digest + " AS build\n" +
		"RUN go build -o /out/app .\n" +
		"FROM alpine:3.24" + digest + "\n" +
		"COPY --from=build /out/app /app\n" +
		"COPY --from=nginx:1.27 /etc/nginx/nginx.conf /etc/nginx/\n"
	fs := cb502Findings(t, src)
	if len(fs) != 1 {
		t.Fatalf("CB502 findings = %+v, want exactly one", fs)
	}
	f := fs[0]
	if f.Severity != report.SeverityNote {
		t.Errorf("severity = %q, want note", f.Severity)
	}
	if want := (report.Location{File: "Dockerfile", Line: 5, EndLine: 5}); f.Location != want {
		t.Errorf("location = %+v, want %+v", f.Location, want)
	}
	if want := "COPY --from=nginx:1.27 is not pinned by digest; the tag can move to a new image and invalidate the cache"; f.Summary != want {
		t.Errorf("summary = %q, want %q", f.Summary, want)
	}
	if ev := evidence502(t, f); ev != (cb502Evidence{Reference: "nginx:1.27", TagKind: "other"}) {
		t.Errorf("evidence = %+v", ev)
	}
	if !reflect.DeepEqual(f.Fix, wantPinFix("nginx:1.27")) {
		t.Errorf("fix = %+v", f.Fix)
	}
}

func TestCB502CopyFromStageIndexAndPinned(t *testing.T) {
	const digest = "@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	src := "FROM alpine" + digest + "\n" +
		"FROM alpine" + digest + "\n" +
		"COPY --from=0 /a /a\n" +
		"COPY --from=busybox" + digest + " /bin/busybox /bin/\n" +
		"COPY --from=scratch / /\n"
	if fs := cb502Findings(t, src); len(fs) != 0 {
		t.Fatalf("CB502 findings = %+v, want none", fs)
	}
}

func TestCB502ShowsReferenceAsWritten(t *testing.T) {
	src := "ARG V=9.9.9-sentinel\nFROM golang:${V}\nCOPY --from=busybox:${V} /bin/busybox /bin/\n"
	r := run(t, newInput(t, src, fstest.MapFS{}))
	fs := findingsWithCode(r, "CB502")
	if len(fs) != 2 {
		t.Fatalf("CB502 findings = %+v, want two", fs)
	}
	for i, ref := range []string{"golang:${V}", "busybox:${V}"} {
		f := fs[i]
		if !strings.Contains(f.Summary, ref) {
			t.Errorf("summary %q lacks %q", f.Summary, ref)
		}
		if ev := evidence502(t, f); ev != (cb502Evidence{Reference: ref, TagKind: "other"}) {
			t.Errorf("evidence = %+v", ev)
		}
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "sentinel") {
		t.Errorf("report contains the ARG default: %s", data)
	}
}
