package buildcontext

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
)

// ErrSourceNotFound reports a COPY or ADD source that is not in the context
// table, including a dangling or looping symlink that has to be followed.
var ErrSourceNotFound = errors.New("source not found in the build context")

// maxLinkHops bounds symlink resolution, as the kernel's limit does.
const maxLinkHops = 255

// Selector is what one context COPY or ADD step reads from the build context
// (design §3.2, ADR-0016). It is persisted, so Sources and Exclude are kept
// as written: ARG and ENV references are expanded in memory only, by Select.
type Selector struct {
	// Sources are the instruction's sources as written.
	Sources []string
	// Wildcard reports that a source as written contains a wildcard. Select
	// treats every expanded source with wildcard characters as a pattern, as
	// BuildKit does, so a reference that expands to one is a pattern too.
	Wildcard bool
	// Exclude holds the --exclude patterns as written; never nil.
	Exclude []string
	// Parents is --parents: the directories above a source count.
	Parents bool
	// Follow reports that a source's trailing symlink is followed; BuildKit
	// always follows it for context sources.
	Follow bool
}

// Selection is the part of the context table a selector reads.
type Selection struct {
	// Paths are the table paths selected, sorted. A followed symlink
	// contributes its target's paths; the context root is never listed.
	Paths []string
	// Digest covers every selected entry's leaf digest and its name relative
	// to the source, in source order.
	Digest [32]byte
	// Unsupported reports a URL or git source: it selects nothing from the
	// context, so the step's inputs are not fully known.
	Unsupported bool
}

// SelectorFor returns the selector of a COPY or ADD instruction. Heredoc
// sources are not read from the context and select nothing.
func SelectorFor(c *dockerfile.Copy) Selector {
	sel := Selector{
		Sources: slices.Clone(c.Sources),
		Exclude: append([]string{}, c.Excludes...),
		Parents: c.Parents,
		Follow:  true,
	}
	for _, s := range sel.Sources {
		if hasWildcard(s) {
			sel.Wildcard = true
		}
	}
	return sel
}

// Select computes the selection of sel over t, following BuildKit's rules
// (design §3.2): a directory source brings its own mode and its subtree; the
// directories above a source count only with Parents; a trailing source
// symlink is followed when Follow is set, and its target contributes under
// the source's name; symlinks inside a selected directory are not followed;
// files such as local ADD archives are opaque; a wildcard selects its
// matches, whose names count; Exclude applies relative to each source; the
// context root's own mode never counts.
//
// expand expands one source or exclude pattern, normally the step's
// dockerfile.Env.Expand; nil leaves them as written. leaf returns the digest
// of one entry's own data and must not depend on Entry.Path. Errors name
// sources as written, never expanded.
func (t *Table) Select(sel Selector, expand func(string) (string, error), leaf func(Entry) [32]byte) (Selection, error) {
	if expand == nil {
		expand = func(s string) (string, error) { return s, nil }
	}
	s := &selecting{t: t, leaf: leaf, h: sha256.New(), paths: map[string]struct{}{}, parents: sel.Parents}
	for _, x := range sel.Exclude {
		p, err := expand(x)
		if err != nil {
			return Selection{}, fmt.Errorf("expand --exclude %q: %w", x, err)
		}
		s.exclude = append(s.exclude, p)
	}

	var out Selection
	for _, src := range sel.Sources {
		word, err := expand(src)
		if err != nil {
			return Selection{}, fmt.Errorf("expand source %q: %w", src, err)
		}
		if isRemote(word) {
			out.Unsupported = true
			continue
		}
		p := strings.TrimPrefix(path.Clean("/"+word), "/")
		if hasWildcard(p) {
			if _, err := path.Match(p, ""); err != nil {
				return Selection{}, fmt.Errorf("source %q: %w", src, err)
			}
			for i := 1; i < len(t.Entries); i++ {
				m := t.Entries[i].Path
				if ok, _ := path.Match(p, m); !ok {
					continue
				}
				if err := s.source(m, sel.Follow); err != nil {
					return Selection{}, fmt.Errorf("%w: %q", err, src)
				}
			}
			continue
		}
		if err := s.source(p, sel.Follow); err != nil {
			return Selection{}, fmt.Errorf("%w: %q", err, src)
		}
	}

	out.Paths = make([]string, 0, len(s.paths))
	for p := range s.paths {
		out.Paths = append(out.Paths, p)
	}
	sort.Strings(out.Paths)
	copy(out.Digest[:], s.h.Sum(nil))
	return out, nil
}

// selecting is the state of one Select call.
type selecting struct {
	t       *Table
	leaf    func(Entry) [32]byte
	h       hash.Hash
	paths   map[string]struct{}
	exclude []string
	parents bool
}

// source adds the cleaned, expanded source name to the selection.
func (s *selecting) source(name string, follow bool) error {
	idx, ok := s.t.resolve(name, follow)
	if !ok {
		return ErrSourceNotFound
	}
	target := s.t.Entries[idx]
	if target.Type != TypeDir {
		if ex, err := s.excluded(path.Base(name)); err != nil || ex {
			return err
		}
	}

	if s.parents && name != "" {
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if i, ok := s.t.lookup(dir); ok {
				s.record('P', dir, s.t.Entries[i])
			}
		}
	}

	s.record('I', name, target)
	if target.Type != TypeDir {
		return nil
	}
	lo, hi := s.t.subtree(target.Path)
	prefix := target.Path + "/"
	if target.Path == "" {
		prefix = ""
	}
	for i := lo; i < hi; i++ {
		e := s.t.Entries[i]
		rel := strings.TrimPrefix(e.Path, prefix)
		ex, err := s.excluded(rel)
		if err != nil {
			return err
		}
		if !ex {
			s.record('E', rel, e)
		}
	}
	return nil
}

// record writes one entry under name into the digest and lists its path.
// The context root contributes no leaf.
func (s *selecting) record(kind byte, name string, e Entry) {
	s.h.Write([]byte{kind})
	s.h.Write([]byte(name))
	s.h.Write([]byte{0})
	if e.Path == "" {
		s.h.Write([]byte{0})
		return
	}
	s.h.Write([]byte{1})
	sum := s.leaf(e)
	s.h.Write(sum[:])
	s.paths[e.Path] = struct{}{}
}

// excluded reports whether rel, relative to a source, matches --exclude.
func (s *selecting) excluded(rel string) (bool, error) {
	if len(s.exclude) == 0 || rel == "" {
		return false, nil
	}
	ex, err := Excludes(s.exclude, rel)
	if err != nil {
		return false, fmt.Errorf("--exclude: %w", err)
	}
	return ex, nil
}

// lookup returns the index of the entry at p.
func (t *Table) lookup(p string) (int, bool) {
	i := sort.Search(len(t.Entries), func(i int) bool { return t.Entries[i].Path >= p })
	return i, i < len(t.Entries) && t.Entries[i].Path == p
}

// subtree returns the index range of the entries below the directory p.
func (t *Table) subtree(p string) (lo, hi int) {
	if p == "" {
		lo, _ = t.lookup("")
		if lo < len(t.Entries) && t.Entries[lo].Path == "" {
			lo++
		}
		return lo, len(t.Entries)
	}
	// Paths below p share the prefix p+"/"; '0' follows '/' in byte order.
	lo = sort.Search(len(t.Entries), func(i int) bool { return t.Entries[i].Path >= p+"/" })
	hi = sort.Search(len(t.Entries), func(i int) bool { return t.Entries[i].Path >= p+"0" })
	return lo, hi
}

// resolve returns the index of the entry p names, following symlinks in its
// directories and, when followLast is set, a trailing symlink. Links resolve
// within the context: an absolute target or ".." cannot leave the root.
func (t *Table) resolve(p string, followLast bool) (int, bool) {
	var rest []string
	if p != "" {
		rest = strings.Split(p, "/")
	}
	cur := ""
	hops := 0
	for len(rest) > 0 {
		next := path.Join(cur, rest[0])
		rest = rest[1:]
		i, ok := t.lookup(next)
		if !ok {
			return 0, false
		}
		e := t.Entries[i]
		if e.Type == TypeSymlink && (len(rest) > 0 || followLast) {
			if hops++; hops > maxLinkHops {
				return 0, false
			}
			base := cur
			if path.IsAbs(e.Link) {
				base = ""
			}
			target := strings.TrimPrefix(path.Join("/", base, e.Link), "/")
			var parts []string
			if target != "" {
				parts = strings.Split(target, "/")
			}
			rest = append(parts, rest...)
			cur = ""
			continue
		}
		if len(rest) > 0 && e.Type != TypeDir {
			return 0, false
		}
		cur = next
	}
	return t.lookup(cur)
}

// hasWildcard reports whether s contains a wildcard character.
func hasWildcard(s string) bool { return strings.ContainsAny(s, "*?[") }

// isRemote reports a URL or git source, which ADD fetches instead of reading
// the context.
func isRemote(s string) bool {
	return strings.Contains(s, "://") || strings.HasPrefix(s, "git@") || strings.HasPrefix(s, "github.com/")
}
