package fingerprint

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
)

func fileEntry(p, body string, mode uint16) buildcontext.Entry {
	return buildcontext.Entry{Path: p, Type: buildcontext.TypeFile, Mode: mode, Size: int64(len(body)), Content: sha256.Sum256([]byte(body))}
}

func dirEntry(p string, mode uint16) buildcontext.Entry {
	return buildcontext.Entry{Path: p, Type: buildcontext.TypeDir, Mode: mode}
}

// sampleTable is the layout of design §4.1: files at the root, a directory
// with a file, a symlink and a FIFO, and an empty directory.
func sampleTable() *buildcontext.Table {
	withX := fileEntry("src/main.go", "package main", 0o644)
	withX.HasXattrs = true
	withX.Xattrs = sha256.Sum256([]byte("user.a=1"))
	return &buildcontext.Table{
		ModesReliable:  true,
		XattrsRecorded: true,
		Entries: []buildcontext.Entry{
			{Path: "", Type: buildcontext.TypeDir},
			fileEntry(".dockerignore", "*.log\n", 0o644),
			fileEntry("Dockerfile", "FROM scratch\n", 0o644),
			dirEntry("empty", 0o755),
			dirEntry("src", 0o755),
			{Path: "src/current", Type: buildcontext.TypeSymlink, Link: "v1.2"},
			withX,
			{Path: "src/pipe", Type: buildcontext.TypeOther, Mode: 0o644},
		},
	}
}

func TestContextDirGrouping(t *testing.T) {
	k := mustKeyer(t, testKey())
	tbl := sampleTable()
	c := EncodeContext(tbl, k)

	if c.Hash != ContextHash || c.Count != 7 {
		t.Fatalf("hash %q count %d, want %q 7", c.Hash, c.Count, ContextHash)
	}
	if !strings.HasPrefix(c.Root, "hmac:") || len(c.Root) != 69 {
		t.Fatalf("root = %q", c.Root)
	}
	if c.ModesUnreliable || c.XattrsUnrecorded {
		t.Fatalf("flags = %v %v", c.ModesUnreliable, c.XattrsUnrecorded)
	}

	keys := make([]string, 0, len(c.Dirs))
	for d := range c.Dirs {
		keys = append(keys, d)
	}
	if want := []string{"", "empty/", "src/"}; !sameSet(keys, want) {
		t.Fatalf("dirs = %q, want %q", keys, want)
	}
	root := c.Dirs[""]
	if root.Mode == nil || *root.Mode != 0 || len(root.Files) != 2 || root.Files[0].Name != ".dockerignore" || root.Files[1].Name != "Dockerfile" {
		t.Fatalf("root dir = %+v", root)
	}
	if e := c.Dirs["empty/"]; e.Mode == nil || *e.Mode != 0o755 || e.Files != nil {
		t.Fatalf("empty dir = %+v", e)
	}
	src := c.Dirs["src/"]
	if src.Mode == nil || *src.Mode != 0o755 || src.Xattrs != "" {
		t.Fatalf("src dir = %+v", src)
	}
	if len(src.Files) != 3 {
		t.Fatalf("src rows = %+v", src.Files)
	}
	if got := src.Files[0]; got != (Node{Name: "current", Type: NodeSymlink, Link: "v1.2"}) {
		t.Errorf("symlink row = %+v", got)
	}
	main := src.Files[1]
	if main.Name != "main.go" || main.Type != NodeFile || main.Mode != 0o644 || main.Size != 12 || len(main.Hash) != 16 || len(main.Xattrs) != 16 {
		t.Errorf("file row = %+v", main)
	}
	if got := src.Files[2]; got != (Node{Name: "pipe", Type: NodeOther, Mode: 0o644}) {
		t.Errorf("other row = %+v", got)
	}

	// The per-file hash is keyed: it is neither the plain SHA-256 nor equal
	// under another key.
	plain := sha256.Sum256([]byte("package main"))
	if strings.HasPrefix(fmt.Sprintf("%x", plain), main.Hash) {
		t.Error("row hash is the plain content hash")
	}
	other := EncodeContext(tbl, mustKeyer(t, bytes.Repeat([]byte{9}, 32)))
	if other.Dirs["src/"].Files[1].Hash == main.Hash || other.Root == c.Root {
		t.Error("row hash or root not keyed")
	}

	// Entry order does not matter; the encoding is canonical.
	shuffled := *tbl
	shuffled.Entries = append([]buildcontext.Entry(nil), tbl.Entries...)
	for i, j := 0, len(shuffled.Entries)-1; i < j; i, j = i+1, j-1 {
		shuffled.Entries[i], shuffled.Entries[j] = shuffled.Entries[j], shuffled.Entries[i]
	}
	if got := EncodeContext(&shuffled, k); !reflect.DeepEqual(got, c) {
		t.Fatalf("encoding depends on entry order:\n got %+v\nwant %+v", got, c)
	}
}

func TestContextFlagsAndImpliedDirs(t *testing.T) {
	k := mustKeyer(t, testKey())
	tbl := &buildcontext.Table{Entries: []buildcontext.Entry{
		{Path: "", Type: buildcontext.TypeDir},
		fileEntry("a/b/c.txt", "c", 0o644), // a and a/b are implied
	}}
	c := EncodeContext(tbl, k)
	if !c.ModesUnreliable || !c.XattrsUnrecorded {
		t.Fatalf("flags = %v %v, want both set", c.ModesUnreliable, c.XattrsUnrecorded)
	}
	if d, ok := c.Dirs["a/b/"]; !ok || d.Mode != nil || len(d.Files) != 1 {
		t.Fatalf("implied dir = %+v (present %v)", d, ok)
	}
	if _, ok := c.Dirs["a/"]; ok {
		t.Fatal("implied directory without rows of its own is listed")
	}
}

func TestContextRootTracksMerkleTree(t *testing.T) {
	k := mustKeyer(t, testKey())
	a := EncodeContext(sampleTable(), k)
	if b := EncodeContext(sampleTable(), k); b.Root != a.Root {
		t.Fatal("root not deterministic")
	}
	tbl := sampleTable()
	tbl.Entries[3].Mode = 0o700 // empty dir mode
	if EncodeContext(tbl, k).Root == a.Root {
		t.Fatal("root ignores a directory mode change")
	}
}

func TestContextDiff(t *testing.T) {
	k := mustKeyer(t, testKey())
	base := sampleTable()
	cur := sampleTable()
	set := func(p string, f func(*buildcontext.Entry)) {
		for i := range cur.Entries {
			if cur.Entries[i].Path == p {
				f(&cur.Entries[i])
				return
			}
		}
		t.Fatalf("no entry %q", p)
	}
	set("Dockerfile", func(e *buildcontext.Entry) { e.Content = sha256.Sum256([]byte("FROM busybox\n")) }) // same size
	set(".dockerignore", func(e *buildcontext.Entry) { e.Mode = 0o755 })
	set("src", func(e *buildcontext.Entry) { e.Mode = 0o775 })
	set("src/current", func(e *buildcontext.Entry) { e.Link = "v1.3" })
	set("src/main.go", func(e *buildcontext.Entry) { e.Xattrs = sha256.Sum256([]byte("user.a=2")) })
	set("src/pipe", func(e *buildcontext.Entry) { e.Mode = 0o600 })
	// Remove the empty directory, add a file in a new directory.
	var kept []buildcontext.Entry
	for _, e := range cur.Entries {
		if e.Path != "empty" {
			kept = append(kept, e)
		}
	}
	cur.Entries = append(kept, dirEntry("new", 0o755), fileEntry("new/n.txt", "n", 0o644))

	d := EncodeContext(cur, k).Diff(EncodeContext(base, k))
	if !d.Comparable {
		t.Fatal("not comparable")
	}
	want := []PathChange{
		{Path: ".dockerignore", Class: ChangeMode},
		{Path: "Dockerfile", Class: ChangeContent},
		{Path: "empty", Class: ChangeRemoved},
		{Path: "new", Class: ChangeAdded},
		{Path: "new/n.txt", Class: ChangeAdded},
		{Path: "src", Class: ChangeDirMode},
		{Path: "src/current", Class: ChangeLink},
		{Path: "src/main.go", Class: ChangeXattr},
		{Path: "src/pipe", Class: ChangeMode},
	}
	if !reflect.DeepEqual(d.Changes, want) {
		t.Fatalf("changes:\n got %+v\nwant %+v", d.Changes, want)
	}

	if d := EncodeContext(base, k).Diff(EncodeContext(sampleTable(), k)); !d.Comparable || len(d.Changes) != 0 || !d.Empty() {
		t.Fatalf("identical contexts: %+v", d)
	}
}

func TestContextDiffCombinedAndTypeChanges(t *testing.T) {
	k := mustKeyer(t, testKey())
	base := &buildcontext.Table{Entries: []buildcontext.Entry{
		{Path: "", Type: buildcontext.TypeDir},
		fileEntry("a", "aaaa", 0o644),
		fileEntry("b", "b", 0o644),
		dirEntry("d", 0o755),
	}, ModesReliable: true, XattrsRecorded: true}
	cur := &buildcontext.Table{Entries: []buildcontext.Entry{
		{Path: "", Type: buildcontext.TypeDir},
		fileEntry("a", "bbbb", 0o755), // content and mode, same size
		{Path: "b", Type: buildcontext.TypeSymlink, Link: "a"},
		fileEntry("d", "now a file", 0o644),
	}, ModesReliable: true, XattrsRecorded: true}
	got := EncodeContext(cur, k).Diff(EncodeContext(base, k)).Changes
	want := []PathChange{
		{Path: "a", Class: ChangeContent},
		{Path: "a", Class: ChangeMode},
		{Path: "b", Class: ChangeAdded},
		{Path: "b", Class: ChangeRemoved},
		{Path: "d", Class: ChangeAdded},
		{Path: "d", Class: ChangeRemoved},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("changes:\n got %+v\nwant %+v", got, want)
	}
}

func TestContextDiffNotComparable(t *testing.T) {
	k := mustKeyer(t, testKey())
	a := EncodeContext(sampleTable(), k)
	b := a
	b.Hash = "sha256-128"
	if d := a.Diff(b); d.Comparable || len(d.Changes) != 0 {
		t.Fatalf("diff across hash algorithms = %+v", d)
	}
}

// TestEncodedSize50k checks the size budget of design §4.1 on a synthetic
// 50 000-file table shaped like ctxgen's corpus (about 2.7 files per
// directory, up to 8 levels deep). Only paths, modes, sizes and keyed hashes
// reach the encoding, so the table is built in memory instead of hashing
// about 850 MiB of generated files in every test run.
func TestEncodedSize50k(t *testing.T) {
	const files = 50000
	tbl := syntheticTable(files, 1)
	k := mustKeyer(t, testKey())
	f := &Fingerprint{Kind: Kind, SchemaVersion: SchemaVersion, ID: "20261208T102001Z-b71e04d2"}
	c := EncodeContext(tbl, k)
	f.Context = &c
	n := len(encode(t, f))
	t.Logf("50 000 files, %d directories: %d bytes gzip", len(tbl.Entries)-files-1, n)
	if n >= 1_250_000 {
		t.Fatalf("encoded size %d bytes, want < 1.25 MB", n)
	}
}

func syntheticTable(files int, seed uint64) *buildcontext.Table {
	r := rand.New(rand.NewPCG(seed, 0x66696e6765727072)) //nolint:gosec // deterministic test data
	dirWords := []string{"src", "pkg", "internal", "cmd", "lib", "api", "web", "docs", "test", "util", "core", "model", "store", "assets", "config"}
	fileWords := []string{"main", "index", "server", "client", "handler", "types", "util", "readme", "config", "schema", "service", "routes", "app", "helpers"}
	exts := []string{".go", ".js", ".ts", ".json", ".md", ".yaml", ".py", ".txt", ".css", ".html"}

	ndirs := int(math.Ceil(float64(files) / 2.7))
	dirs := []string{""}
	depth := map[string]int{"": 0}
	entries := []buildcontext.Entry{{Path: "", Type: buildcontext.TypeDir}}
	for len(dirs) < ndirs {
		parent := dirs[r.IntN(len(dirs))]
		if depth[parent] >= 8 {
			continue
		}
		name := fmt.Sprintf("%s%d", dirWords[r.IntN(len(dirWords))], len(dirs))
		d := name
		if parent != "" {
			d = parent + "/" + name
		}
		dirs = append(dirs, d)
		depth[d] = depth[parent] + 1
		entries = append(entries, dirEntry(d, 0o755))
	}
	for i := 0; i < files; i++ {
		d := dirs[i%len(dirs)]
		if i >= len(dirs) {
			d = dirs[r.IntN(len(dirs))]
		}
		name := fmt.Sprintf("%s%d%s", fileWords[r.IntN(len(fileWords))], i, exts[r.IntN(len(exts))])
		p := name
		if d != "" {
			p = d + "/" + name
		}
		var content [32]byte
		binary.LittleEndian.PutUint64(content[:], r.Uint64())
		binary.LittleEndian.PutUint64(content[8:], r.Uint64())
		size := int64(math.Exp(math.Log(4096) + 1.2*r.NormFloat64()))
		entries = append(entries, buildcontext.Entry{Path: p, Type: buildcontext.TypeFile, Mode: 0o644, Size: size, Content: content})
	}
	return &buildcontext.Table{Entries: entries, ModesReliable: true, XattrsRecorded: true}
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]int{}
	for _, s := range a {
		m[s]++
	}
	for _, s := range b {
		m[s]--
	}
	for _, v := range m {
		if v != 0 {
			return false
		}
	}
	return true
}
