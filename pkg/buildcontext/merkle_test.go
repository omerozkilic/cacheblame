package buildcontext

import (
	"crypto/sha256"
	"encoding/binary"
	"math/rand/v2"
	"testing"
)

// testLeaf hashes an entry's type, mode, size, link and content.
func testLeaf(e Entry) [32]byte {
	h := sha256.New()
	var hdr [11]byte
	hdr[0] = byte(e.Type)
	binary.BigEndian.PutUint16(hdr[1:], e.Mode)
	binary.BigEndian.PutUint64(hdr[3:], uint64(e.Size))
	h.Write(hdr[:])
	h.Write([]byte(e.Link))
	h.Write([]byte{0})
	h.Write(e.Content[:])
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func sampleTable() *Table {
	file := func(p, body string) Entry {
		return Entry{Path: p, Type: TypeFile, Mode: 0o644, Size: int64(len(body)), Content: sha256.Sum256([]byte(body))}
	}
	dir := func(p string) Entry { return Entry{Path: p, Type: TypeDir, Mode: 0o755} }
	return &Table{Entries: []Entry{
		{Path: "", Type: TypeDir},
		dir("a"),
		file("a/x.txt", "x"),
		file("a/y.txt", "y"),
		dir("b"),
		file("b/z.txt", "z"),
		{Path: "b/link", Type: TypeSymlink, Link: "z.txt"},
		file("top.txt", "t"),
	}}
}

func TestMerkleRootChangesOnContent(t *testing.T) {
	base := BuildTree(sampleTable(), testLeaf).Root()

	changed := sampleTable()
	changed.Entries[2].Content = sha256.Sum256([]byte("X"))
	if BuildTree(changed, testLeaf).Root() == base {
		t.Error("content change kept the root")
	}

	renamed := sampleTable()
	renamed.Entries[2].Path = "a/w.txt"
	if BuildTree(renamed, testLeaf).Root() == base {
		t.Error("rename kept the root")
	}

	moded := sampleTable()
	moded.Entries[1].Mode = 0o700
	if BuildTree(moded, testLeaf).Root() == base {
		t.Error("directory mode change kept the root")
	}

	emptyDir := sampleTable()
	emptyDir.Entries = append(emptyDir.Entries, Entry{Path: "c", Type: TypeDir, Mode: 0o755})
	if BuildTree(emptyDir, testLeaf).Root() == base {
		t.Error("added empty directory kept the root")
	}

	if BuildTree(sampleTable(), testLeaf).Root() != base {
		t.Error("root not deterministic")
	}
}

func TestMerkleRootStableUnderReorder(t *testing.T) {
	base := BuildTree(sampleTable(), testLeaf).Root()
	r := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < 20; i++ {
		tbl := sampleTable()
		r.Shuffle(len(tbl.Entries), func(i, j int) { tbl.Entries[i], tbl.Entries[j] = tbl.Entries[j], tbl.Entries[i] })
		if got := BuildTree(tbl, testLeaf).Root(); got != base {
			t.Fatalf("shuffle %d: root %x, want %x", i, got, base)
		}
	}
}

func TestMerkleDirDigest(t *testing.T) {
	base := BuildTree(sampleTable(), testLeaf)

	changed := sampleTable()
	changed.Entries[2].Content = sha256.Sum256([]byte("X")) // a/x.txt
	tr := BuildTree(changed, testLeaf)

	a0, ok := base.Dir("a")
	if !ok {
		t.Fatal(`Dir("a") not found`)
	}
	a1, _ := tr.Dir("a")
	if a0 == a1 {
		t.Error(`Dir("a") unchanged after a/x.txt changed`)
	}
	b0, _ := base.Dir("b")
	b1, ok := tr.Dir("b")
	if !ok || b0 != b1 {
		t.Error(`Dir("b") changed although nothing below it did`)
	}
	if r, ok := tr.Dir(""); !ok || r != tr.Root() {
		t.Error(`Dir("") is not the root`)
	}
	for _, p := range []string{"top.txt", "missing", "a/x.txt"} {
		if _, ok := tr.Dir(p); ok {
			t.Errorf("Dir(%q) found a directory", p)
		}
	}

	// Identical subtrees at different places have identical digests: the name
	// belongs to the parent.
	same := &Table{Entries: []Entry{
		{Path: "", Type: TypeDir},
		{Path: "p", Type: TypeDir, Mode: 0o755},
		{Path: "p/f", Type: TypeFile, Mode: 0o644},
		{Path: "q", Type: TypeDir, Mode: 0o755},
		{Path: "q/f", Type: TypeFile, Mode: 0o644},
	}}
	st := BuildTree(same, testLeaf)
	p, _ := st.Dir("p")
	q, _ := st.Dir("q")
	if p != q {
		t.Error("identical subtrees have different digests")
	}
}

func TestMerkleImpliedParents(t *testing.T) {
	// A table without explicit directory entries still yields a tree.
	tbl := &Table{Entries: []Entry{{Path: "a/b/c", Type: TypeFile}}}
	tr := BuildTree(tbl, testLeaf)
	if _, ok := tr.Dir("a/b"); !ok {
		t.Error(`Dir("a/b") missing for an implied parent`)
	}
}
