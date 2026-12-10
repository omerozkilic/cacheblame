package fakebuildx

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/buildx"
)

const mstage = "../../cli/testdata/build/mstage-docker"

var _ buildx.Runner = (*Runner)(nil)

func TestReplaysBuildsInOrder(t *testing.T) {
	r := New(mstage, "b1", "b2")
	meta := filepath.Join(t.TempDir(), "meta.json")
	for _, want := range []string{"s9bzj4kiwe6cxd420kr2so5bn", "unwwf3ofnu0lhow3ipz5psh1n"} {
		var lines int
		code, err := r.Stream(context.Background(), []string{"buildx", "build", "--progress=rawjson", "--metadata-file", meta, "."},
			[]string{"BUILDX_METADATA_PROVENANCE=disabled"}, &bytes.Buffer{}, func([]byte) { lines++ })
		if err != nil || code != 0 {
			t.Fatalf("Stream = %d, %v", code, err)
		}
		if lines == 0 {
			t.Fatal("no stderr lines replayed")
		}
		b, err := os.ReadFile(meta)
		if err != nil || !strings.Contains(string(b), want) {
			t.Fatalf("metadata = %q, %v; want ref %s", b, err, want)
		}
	}
	if got := len(r.BuildCalls()); got != 2 {
		t.Fatalf("recorded %d build calls, want 2", got)
	}
	if env := r.Calls()[0].Env; len(env) != 1 || env[0] != "BUILDX_METADATA_PROVENANCE=disabled" {
		t.Fatalf("recorded env = %q", env)
	}
}

func TestVersionInspectHistory(t *testing.T) {
	r := New(mstage)
	ctx := context.Background()
	out, _, err := r.Output(ctx, []string{"buildx", "version"})
	if v, perr := buildx.ParseVersion(string(out)); err != nil || perr != nil || !v.AtLeast(buildx.MinExplain) {
		t.Fatalf("version = %q, %v", out, err)
	}
	out, _, err = r.Output(ctx, []string{"buildx", "inspect"})
	info, perr := buildx.ParseInspect(string(out))
	if err != nil || perr != nil || info.Name != "default" || info.Driver != "docker" || info.BuildKitVersion != "v0.34.2" {
		t.Fatalf("inspect = %+v, %v, %v", info, err, perr)
	}
	out, _, err = r.Output(ctx, []string{"buildx", "history", "inspect", "--builder", "default", "unwwf3ofnu0lhow3ipz5psh1n", "--format", "json"})
	if err != nil || !strings.Contains(string(out), `"Ref": "unwwf3ofnu0lhow3ipz5psh1n"`) {
		t.Fatalf("history inspect = %.80q, %v", out, err)
	}
	out, _, err = r.Output(ctx, []string{"buildx", "history", "inspect", "attachment", "--builder", "default", "s9bzj4kiwe6cxd420kr2so5bn", "sha256:x"})
	if err != nil || len(out) == 0 {
		t.Fatalf("attachment = %d bytes, %v", len(out), err)
	}
	if _, _, err := r.Output(ctx, []string{"buildx", "history", "inspect", "nope"}); err == nil {
		t.Fatal("unknown ref: want an error")
	}
	r.NoHistory = true
	if _, _, err := r.Output(ctx, []string{"buildx", "history", "inspect", "s9bzj4kiwe6cxd420kr2so5bn"}); err == nil {
		t.Fatal("NoHistory: want an error")
	}
}

func TestStdoutExitCodeAndRefs(t *testing.T) {
	r := New("../../cli/testdata/build/fail-docker", "b1")
	r.Stdout = []byte("artefact")
	r.RefsDir = t.TempDir()
	var stdout bytes.Buffer
	code, err := r.Stream(context.Background(), []string{"buildx", "build", "--metadata-file", filepath.Join(t.TempDir(), "m.json")},
		nil, &stdout, func([]byte) {})
	if err != nil || code != 1 {
		t.Fatalf("Stream = %d, %v; want exit 1", code, err)
	}
	if stdout.String() != "artefact" {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if _, err := os.Stat(filepath.Join(r.RefsDir, "default", "default", "ptnme9jq903mw91obpe9124o1")); err != nil {
		t.Fatalf("ref file: %v", err)
	}
}

func TestHistoryListLogsAndEviction(t *testing.T) {
	r := New("../../cli/testdata/explain/mstage-docker")
	ctx := context.Background()
	out, _, err := r.Output(ctx, []string{"buildx", "history", "ls", "--format", "json"})
	if err != nil || !strings.Contains(string(out), "default/default/unwwf3ofnu0lhow3ipz5psh1n") {
		t.Fatalf("history ls = %q, %v", out, err)
	}
	_, logs, err := r.Output(ctx, []string{"buildx", "history", "logs", "--builder", "default", "unwwf3ofnu0lhow3ipz5psh1n", "--progress=rawjson"})
	if err != nil || !bytes.Contains(logs, []byte(`"vertexes"`)) {
		t.Fatalf("history logs = %.80q, %v", logs, err)
	}

	r.Evicted = []string{"unwwf3ofnu0lhow3ipz5psh1n"}
	for _, args := range [][]string{
		{"buildx", "history", "inspect", "--builder", "default", "unwwf3ofnu0lhow3ipz5psh1n", "--format", "json"},
		{"buildx", "history", "inspect", "attachment", "unwwf3ofnu0lhow3ipz5psh1n", "sha256:x"},
		{"buildx", "history", "logs", "unwwf3ofnu0lhow3ipz5psh1n", "--progress=rawjson"},
	} {
		_, stderr, err := r.Output(ctx, args)
		if err == nil || !strings.Contains(string(stderr), "no record found") {
			t.Fatalf("%q on an evicted record = %q, %v; want not found", args, stderr, err)
		}
	}
	out, _, err = r.Output(ctx, []string{"buildx", "history", "ls", "--format", "json"})
	if err != nil || strings.Contains(string(out), "unwwf3ofnu0lhow3ipz5psh1n") {
		t.Fatalf("history ls lists an evicted record: %q, %v", out, err)
	}
	if _, _, err := r.Output(ctx, []string{"buildx", "history", "inspect", "s9bzj4kiwe6cxd420kr2so5bn"}); err != nil {
		t.Fatalf("other records stay: %v", err)
	}
}
