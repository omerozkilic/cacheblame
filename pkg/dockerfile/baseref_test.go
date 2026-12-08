package dockerfile

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// lastRef returns the base of the last stage, or, when copyFrom is set, the
// resolution of the --from of the last COPY of the last stage.
func lastRef(t *testing.T, f *File, copyFrom bool) BaseRef {
	t.Helper()
	s := f.Stages[len(f.Stages)-1]
	if !copyFrom {
		return s.Base
	}
	for i := len(s.Instructions) - 1; i >= 0; i-- {
		if c := s.Instructions[i].Copy; c != nil && c.From != "" {
			return f.ResolveRef(c.From, s.Index)
		}
	}
	t.Fatal("no COPY --from in the last stage")
	return BaseRef{}
}

func TestResolveRef(t *testing.T) {
	const digest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	tests := []struct {
		name       string
		src        string
		copyFrom   bool
		raw        string
		kind       BaseKind
		tag        TagKind
		pinned     bool
		stageIndex int
	}{
		{name: "no tag", src: "FROM alpine\n", raw: "alpine", kind: BaseImage, tag: TagNone},
		{name: "latest", src: "FROM alpine:latest\n", raw: "alpine:latest", kind: BaseImage, tag: TagLatest},
		{name: "version tag", src: "FROM alpine:3.24\n", raw: "alpine:3.24", kind: BaseImage, tag: TagOther},
		{name: "digest", src: "FROM alpine:3.24@" + digest + "\n", raw: "alpine:3.24@" + digest, kind: BaseImage, tag: TagOther, pinned: true},
		{name: "digest without tag", src: "FROM alpine@" + digest + "\n", raw: "alpine@" + digest, kind: BaseImage, tag: TagNone, pinned: true},
		{name: "registry port is not a tag", src: "FROM localhost:5000/app\n", raw: "localhost:5000/app", kind: BaseImage, tag: TagNone},
		{name: "registry port and tag", src: "FROM localhost:5000/app:latest\n", raw: "localhost:5000/app:latest", kind: BaseImage, tag: TagLatest},
		{name: "scratch", src: "FROM scratch\n", raw: "scratch", kind: BaseScratch},
		{name: "earlier stage", src: "FROM alpine AS build\nFROM build\n", raw: "build", kind: BaseStage, stageIndex: 0},
		{name: "earlier stage, other case", src: "FROM alpine AS build\nFROM Build\n", raw: "Build", kind: BaseStage, stageIndex: 0},
		{name: "copy from stage index", src: "FROM alpine\nFROM scratch\nCOPY --from=0 /a /a\n", copyFrom: true, raw: "0", kind: BaseStage, stageIndex: 0},
		{name: "copy from stage name", src: "FROM alpine AS one\nFROM alpine AS two\nFROM scratch\nCOPY --from=two /a /a\n", copyFrom: true, raw: "two", kind: BaseStage, stageIndex: 1},
		{name: "copy from image", src: "FROM scratch\nCOPY --from=nginx:1.27 /a /a\n", copyFrom: true, raw: "nginx:1.27", kind: BaseImage, tag: TagOther},
		{name: "arg default in tag", src: "ARG GO_VERSION=1.27\nFROM golang:${GO_VERSION}-alpine\n", raw: "golang:${GO_VERSION}-alpine", kind: BaseImage, tag: TagOther},
		{name: "arg without default", src: "ARG BUILD_FROM\nFROM ${BUILD_FROM}\n", raw: "${BUILD_FROM}", kind: BaseUnresolved},
		{name: "undeclared variable", src: "FROM ${NOWHERE}\n", raw: "${NOWHERE}", kind: BaseUnresolved},
		{name: "whole reference from arg", src: "ARG BASE=alpine\nFROM ${BASE}\n", raw: "${BASE}", kind: BaseImage, tag: TagNone},
		{name: "arg default from earlier arg", src: "ARG V=latest\nARG BASE=alpine:${V}\nFROM $BASE\n", raw: "$BASE", kind: BaseImage, tag: TagLatest},
		{name: "redeclared meta arg keeps its default", src: "ARG BASE=alpine\nARG BASE\nFROM ${BASE}\n", raw: "${BASE}", kind: BaseImage, tag: TagNone},
		{name: "later meta arg wins", src: "ARG BASE\nARG BASE=alpine\nFROM ${BASE}\n", raw: "${BASE}", kind: BaseImage, tag: TagNone},
		{
			name: "platform arg selects a stage",
			src:  "FROM alpine AS binaries-linux\nFROM alpine AS binaries-windows\nFROM binaries-$TARGETOS\n",
			raw:  "binaries-$TARGETOS", kind: BaseStage, stageIndex: 0,
		},
		{name: "platform arg in an image", src: "FROM --platform=$BUILDPLATFORM golang:1.27\n", raw: "golang:1.27", kind: BaseImage, tag: TagOther},
		{name: "platform arg in the tag", src: "FROM alpine:${TARGETARCH}\n", raw: "alpine:${TARGETARCH}", kind: BaseImage, tag: TagOther},
		{name: "platform arg matching no stage", src: "FROM alpine AS other\nFROM binaries-$TARGETOS\n", raw: "binaries-$TARGETOS", kind: BaseImage, tag: TagNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse("Dockerfile", []byte(tt.src))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			b := lastRef(t, f, tt.copyFrom)
			if b.Raw != tt.raw {
				t.Errorf("Raw = %q, want %q", b.Raw, tt.raw)
			}
			if b.Kind != tt.kind {
				t.Errorf("Kind = %v, want %v", b.Kind, tt.kind)
			}
			if got := b.TagKind(); got != tt.tag {
				t.Errorf("TagKind() = %v, want %v", got, tt.tag)
			}
			if got := b.Pinned(); got != tt.pinned {
				t.Errorf("Pinned() = %v, want %v", got, tt.pinned)
			}
			if tt.kind == BaseStage && b.StageIndex != tt.stageIndex {
				t.Errorf("StageIndex = %d, want %d", b.StageIndex, tt.stageIndex)
			}
		})
	}
}

func TestResolveRefOnlySeesEarlierStages(t *testing.T) {
	f, err := Parse("Dockerfile", []byte("FROM alpine AS build\nFROM scratch\n"))
	if err != nil {
		t.Fatal(err)
	}
	if b := f.ResolveRef("build", 0); b.Kind != BaseImage {
		t.Errorf("ResolveRef(build, 0).Kind = %v, want BaseImage", b.Kind)
	}
	if b := f.ResolveRef("build", 1); b.Kind != BaseStage || b.StageIndex != 0 {
		t.Errorf("ResolveRef(build, 1) = Kind %v, StageIndex %d; want BaseStage, 0", b.Kind, b.StageIndex)
	}
}

func TestBaseRefNeverRevealsDefaults(t *testing.T) {
	const sentinel = "9.9.9-sentinel"
	f, err := Parse("Dockerfile", []byte("ARG GO_VERSION="+sentinel+"\nFROM golang:${GO_VERSION}\n"))
	if err != nil {
		t.Fatal(err)
	}
	s := f.Stages[0]
	if s.Base.TagKind() != TagOther {
		// The default must have been used for resolution.
		t.Fatalf("TagKind() = %v, want TagOther", s.Base.TagKind())
	}
	js, err := json.Marshal(s.Base)
	if err != nil {
		t.Fatal(err)
	}
	outputs := map[string]string{
		"%v":           fmt.Sprintf("%v", s.Base),
		"%+v":          fmt.Sprintf("%+v", s.Base),
		"%#v":          fmt.Sprintf("%#v", s.Base),
		"%s":           fmt.Sprintf("%s", s.Base),
		"%q":           fmt.Sprintf("%q", s.Base),
		"%+v of Stage": fmt.Sprintf("%+v", s),
		"%#v of Stage": fmt.Sprintf("%#v", s),
		"json":         string(js),
		"String()":     s.Base.String(),
		"GoString()":   s.Base.GoString(),
	}
	for name, out := range outputs {
		if strings.Contains(out, sentinel) {
			// Do not print out: it contains the default (D8).
			t.Errorf("%s output contains the ARG default", name)
		}
	}
	if got := s.Base.String(); got != "golang:${GO_VERSION}" {
		t.Errorf("String() = %q, want the reference as written", got)
	}
}
