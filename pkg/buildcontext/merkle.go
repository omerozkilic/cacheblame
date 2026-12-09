package buildcontext

import (
	"crypto/sha256"
	"sort"
	"strings"
)

// Tree is a Merkle tree over a Table. A file's node digest is its leaf
// digest; a directory's digest covers its own leaf digest and each child's
// name and digest in name order, so identical subtrees have identical
// digests wherever they are.
type Tree struct {
	dirs map[string][32]byte
}

type treeDir struct {
	entry    *Entry
	children []treeChild
}

type treeChild struct {
	name string
	path string
	dir  bool
	leaf [32]byte
}

// BuildTree computes the Merkle tree of t. leaf returns the digest of one
// entry's own data (keyed by the caller where it is persisted). Entry order
// does not matter; directories missing from t are implied by their
// descendants and contribute no leaf of their own.
func BuildTree(t *Table, leaf func(Entry) [32]byte) *Tree {
	dirs := map[string]*treeDir{"": {}}
	var ensure func(p string) *treeDir
	ensure = func(p string) *treeDir {
		if d, ok := dirs[p]; ok {
			return d
		}
		d := &treeDir{}
		dirs[p] = d
		parent, name := splitPath(p)
		pd := ensure(parent)
		pd.children = append(pd.children, treeChild{name: name, path: p, dir: true})
		return d
	}

	for i := range t.Entries {
		e := &t.Entries[i]
		if e.Type == TypeDir {
			d := ensure(e.Path)
			d.entry = e
			continue
		}
		parent, name := splitPath(e.Path)
		pd := ensure(parent)
		pd.children = append(pd.children, treeChild{name: name, path: e.Path, leaf: leaf(*e)})
	}

	tr := &Tree{dirs: make(map[string][32]byte, len(dirs))}
	var digest func(p string) [32]byte
	digest = func(p string) [32]byte {
		d := dirs[p]
		sort.Slice(d.children, func(i, j int) bool { return d.children[i].name < d.children[j].name })
		h := sha256.New()
		if d.entry != nil {
			own := leaf(*d.entry)
			h.Write([]byte{1})
			h.Write(own[:])
		} else {
			h.Write([]byte{0})
		}
		for _, c := range d.children {
			sum := c.leaf
			if c.dir {
				sum = digest(c.path)
			}
			h.Write([]byte(c.name))
			h.Write([]byte{0})
			h.Write(sum[:])
		}
		var out [32]byte
		copy(out[:], h.Sum(nil))
		tr.dirs[p] = out
		return out
	}
	digest("")
	return tr
}

// Root returns the digest of the context root.
func (tr *Tree) Root() [32]byte { return tr.dirs[""] }

// Dir returns the digest of the directory at the slash-separated path; ""
// is the root. ok is false when path is not a directory of the tree.
func (tr *Tree) Dir(p string) (sum [32]byte, ok bool) {
	sum, ok = tr.dirs[p]
	return sum, ok
}

// splitPath splits a non-root path into its parent ("" for top-level
// entries) and its base name.
func splitPath(p string) (parent, name string) {
	i := strings.LastIndexByte(p, '/')
	if i < 0 {
		return "", p
	}
	return p[:i], p[i+1:]
}
