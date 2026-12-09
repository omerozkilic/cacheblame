package fingerprint

import (
	"encoding/hex"
	"sort"
	"strings"

	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
)

// ContextHash names the per-file hash of the context table: the first 64
// bits of a keyed SHA-256 leaf.
const ContextHash = "sha256-64"

// Context is the build-context table (ADR-0016), grouped by directory.
type Context struct {
	// Root is the keyed digest of the Merkle root over all entries.
	Root string `json:"root,omitempty"`
	Hash string `json:"hash"`
	// Count is the number of paths, the context root excluded.
	Count int `json:"count"`
	// ModesUnreliable is set where the operating system has no Unix
	// permission bits; modes are then not compared.
	ModesUnreliable bool `json:"modesUnreliable,omitempty"`
	// XattrsUnrecorded is set where extended attributes could not be read;
	// xattrs are then not compared.
	XattrsUnrecorded bool `json:"xattrsUnrecorded,omitempty"`
	// Dirs maps a directory path with a trailing slash ("" for the context
	// root) to the directory's own metadata and its non-directory entries.
	Dirs map[string]Dir `json:"dirs"`
}

// Dir is one directory of the context table.
type Dir struct {
	// Mode is the 12-bit mode; nil for a directory that is implied by its
	// entries but not part of the context itself.
	Mode *uint16 `json:"m,omitempty"`
	// Xattrs is the 64-bit keyed digest of the directory's xattrs.
	Xattrs string `json:"x,omitempty"`
	// Files are the directory's files, symlinks and other entries, sorted
	// by name. Subdirectories have their own Dirs entry.
	Files []Node `json:"f,omitempty"`
}

// NodeType is the type of a context row.
type NodeType uint8

// Row types.
const (
	NodeFile NodeType = iota + 1
	NodeSymlink
	NodeOther
)

const (
	tagSymlink = "l"
	tagOther   = "o"
)

// Node is one non-directory entry. It is encoded as a JSON array (see
// MarshalJSON).
type Node struct {
	Name string
	Type NodeType
	// Mode is the 12-bit mode of a file or other entry.
	Mode uint16
	// Size is a file's size.
	Size int64
	// Hash is the first 64 bits of the file's keyed content leaf, 16 hex
	// digits. Mode and xattrs are not part of it.
	Hash string
	// Link is a symlink's target as stored.
	Link string
	// Xattrs is the 64-bit keyed digest of the entry's xattrs, if any.
	Xattrs string
}

// EncodeContext encodes a scanned context table with k: per-file rows grouped
// by directory, 64-bit keyed hashes and the keyed Merkle root.
func EncodeContext(t *buildcontext.Table, k *Keyer) Context {
	c := Context{
		Hash:             ContextHash,
		ModesUnreliable:  !t.ModesReliable,
		XattrsUnrecorded: !t.XattrsRecorded,
		Dirs:             map[string]Dir{},
	}
	xattrs := func(e buildcontext.Entry) string {
		if !e.HasXattrs {
			return ""
		}
		return k.short(KindFile, "xattrs", e.Xattrs[:])
	}
	for _, e := range t.Entries {
		if e.Type == buildcontext.TypeDir {
			key := dirKey(e.Path)
			d := c.Dirs[key]
			mode := e.Mode
			d.Mode = &mode
			d.Xattrs = xattrs(e)
			c.Dirs[key] = d
			if e.Path != "" {
				c.Count++
			}
			continue
		}
		c.Count++
		parent, name := splitPath(e.Path)
		n := Node{Name: name}
		switch e.Type {
		case buildcontext.TypeFile:
			leaf := k.contentLeaf(e)
			n.Type, n.Mode, n.Size, n.Hash, n.Xattrs = NodeFile, e.Mode, e.Size, hex.EncodeToString(leaf[:8]), xattrs(e)
		case buildcontext.TypeSymlink:
			n.Type, n.Link = NodeSymlink, e.Link
		default:
			n.Type, n.Mode, n.Xattrs = NodeOther, e.Mode, xattrs(e)
		}
		key := dirKey(parent)
		d := c.Dirs[key]
		d.Files = append(d.Files, n)
		c.Dirs[key] = d
	}
	for _, d := range c.Dirs {
		sort.Slice(d.Files, func(i, j int) bool { return d.Files[i].Name < d.Files[j].Name })
	}
	root := buildcontext.BuildTree(t, k.FileLeaf).Root()
	c.Root = k.Digest(KindTree, "", root[:])
	return c
}

// ChangeClass is the kind of a path change between two context tables.
type ChangeClass string

// Change classes. Added and Removed map to CB003, Content and Link to CB001,
// Mode to CB002, DirMode and Xattr to CB002 "possible" (design §0.2).
const (
	ChangeAdded   ChangeClass = "added"
	ChangeRemoved ChangeClass = "removed"
	ChangeContent ChangeClass = "content"
	ChangeMode    ChangeClass = "mode"
	ChangeDirMode ChangeClass = "dir-mode"
	ChangeXattr   ChangeClass = "xattr"
	ChangeLink    ChangeClass = "link"
)

// PathChange is one change of one path.
type PathChange struct {
	// Path is slash-separated and relative to the context root.
	Path  string
	Class ChangeClass
}

// ContextDiff lists the changes from a baseline context to the current one,
// sorted by path and class. A path whose type changed is both removed and
// added.
type ContextDiff struct {
	// Comparable is false when the two tables use different hash
	// algorithms; Changes is then empty.
	Comparable bool
	Changes    []PathChange
}

// Empty reports whether nothing changed.
func (d ContextDiff) Empty() bool { return len(d.Changes) == 0 }

// item is one path of a flattened context table.
type item struct {
	dir  *Dir
	node Node
}

// Diff compares c with base. Modes are not compared when either table has
// unreliable modes, xattrs not when either did not record them.
func (c Context) Diff(base Context) ContextDiff {
	if c.Hash != base.Hash {
		return ContextDiff{}
	}
	cur, old := c.flatten(), base.flatten()
	modes := !c.ModesUnreliable && !base.ModesUnreliable
	xattrs := !c.XattrsUnrecorded && !base.XattrsUnrecorded

	d := ContextDiff{Comparable: true}
	add := func(p string, cl ChangeClass) { d.Changes = append(d.Changes, PathChange{Path: p, Class: cl}) }
	for p, a := range cur {
		b, ok := old[p]
		if !ok {
			add(p, ChangeAdded)
			continue
		}
		switch {
		case a.dir != nil && b.dir != nil:
			if modes && *a.dir.Mode != *b.dir.Mode {
				add(p, ChangeDirMode)
			}
			if xattrs && a.dir.Xattrs != b.dir.Xattrs {
				add(p, ChangeXattr)
			}
		case a.dir != nil || b.dir != nil || a.node.Type != b.node.Type:
			add(p, ChangeAdded)
			add(p, ChangeRemoved)
		default:
			x, y := a.node, b.node
			if x.Type == NodeSymlink {
				if x.Link != y.Link {
					add(p, ChangeLink)
				}
				continue
			}
			if x.Type == NodeFile && (x.Hash != y.Hash || x.Size != y.Size) {
				add(p, ChangeContent)
			}
			if modes && x.Mode != y.Mode {
				add(p, ChangeMode)
			}
			if xattrs && x.Xattrs != y.Xattrs {
				add(p, ChangeXattr)
			}
		}
	}
	for p := range old {
		if _, ok := cur[p]; !ok {
			add(p, ChangeRemoved)
		}
	}
	sort.Slice(d.Changes, func(i, j int) bool {
		if d.Changes[i].Path != d.Changes[j].Path {
			return d.Changes[i].Path < d.Changes[j].Path
		}
		return d.Changes[i].Class < d.Changes[j].Class
	})
	return d
}

// flatten maps every path of c to its row or directory. The context root and
// implied directories are left out: they are not entries of their own.
func (c Context) flatten() map[string]item {
	m := make(map[string]item, c.Count)
	for key, d := range c.Dirs {
		if key != "" && d.Mode != nil {
			d := d
			m[strings.TrimSuffix(key, "/")] = item{dir: &d}
		}
		for _, n := range d.Files {
			m[key+n.Name] = item{node: n}
		}
	}
	return m
}

// dirKey turns a directory path into its Dirs key.
func dirKey(p string) string {
	if p == "" {
		return ""
	}
	return p + "/"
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
