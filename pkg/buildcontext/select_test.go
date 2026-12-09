package buildcontext

import (
	"crypto/sha256"
	"errors"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
)

// selFile, selDir and selLink build table entries for selection tests.
func selFile(p, body string) Entry {
	return Entry{Path: p, Type: TypeFile, Mode: 0o644, Size: int64(len(body)), Content: sha256.Sum256([]byte(body))}
}

func selDir(p string) Entry { return Entry{Path: p, Type: TypeDir, Mode: 0o755} }

func selLink(p, target string) Entry { return Entry{Path: p, Type: TypeSymlink, Link: target} }

// selTable returns a table of the context root plus entries, sorted by path.
func selTable(entries ...Entry) *Table {
	es := append([]Entry{{Path: "", Type: TypeDir}}, entries...)
	sort.Slice(es, func(i, j int) bool { return es[i].Path < es[j].Path })
	return &Table{Entries: es}
}

// with returns a copy of t where the entry at p is changed by fn, sorted
// again by path.
func with(t *Table, p string, fn func(*Entry)) *Table {
	for i, e := range t.Entries {
		if e.Path == p {
			fn(&e)
			es := slices.Concat(t.Entries[:i], []Entry{e}, t.Entries[i+1:])
			sort.Slice(es, func(i, j int) bool { return es[i].Path < es[j].Path })
			return &Table{Entries: es}
		}
	}
	panic("no entry " + p)
}

func mustSelect(t *testing.T, tb *Table, sel Selector) Selection {
	t.Helper()
	s, err := tb.Select(sel, nil, testLeaf)
	if err != nil {
		t.Fatalf("Select(%v): %v", sel.Sources, err)
	}
	return s
}

func appTable() *Table {
	return selTable(
		selDir("app"),
		selFile("app/a.txt", "a"),
		selFile("app/x.log", "log"),
		selDir("app/sub"),
		selFile("app/sub/c.txt", "c"),
		selFile("other.txt", "o"),
	)
}

func TestSelectDirIncludesOwnModeAndSubtree(t *testing.T) {
	sel := Selector{Sources: []string{"app"}, Follow: true}
	base := mustSelect(t, appTable(), sel)

	want := []string{"app", "app/a.txt", "app/sub", "app/sub/c.txt", "app/x.log"}
	if !slices.Equal(base.Paths, want) {
		t.Errorf("Paths = %v, want %v", base.Paths, want)
	}
	for _, tc := range []struct {
		name string
		path string
		fn   func(*Entry)
	}{
		{"own mode", "app", func(e *Entry) { e.Mode = 0o700 }},
		{"subdir mode", "app/sub", func(e *Entry) { e.Mode = 0o700 }},
		{"file content", "app/sub/c.txt", func(e *Entry) { e.Content = sha256.Sum256([]byte("C")) }},
		{"file mode", "app/a.txt", func(e *Entry) { e.Mode = 0o755 }},
		{"rename", "app/a.txt", func(e *Entry) { e.Path = "app/b.txt" }},
	} {
		if got := mustSelect(t, with(appTable(), tc.path, tc.fn), sel); got.Digest == base.Digest {
			t.Errorf("%s: digest unchanged", tc.name)
		}
	}
	if got := mustSelect(t, with(appTable(), "other.txt", func(e *Entry) { e.Content = sha256.Sum256([]byte("O")) }), sel); got.Digest != base.Digest {
		t.Error("a file outside the source changed the digest")
	}
}

func TestSelectParentsOnlyWithFlag(t *testing.T) {
	plain := Selector{Sources: []string{"app/sub/c.txt"}, Follow: true}
	parents := Selector{Sources: []string{"app/sub/c.txt"}, Parents: true, Follow: true}
	chmodParent := with(appTable(), "app", func(e *Entry) { e.Mode = 0o700 })

	p0 := mustSelect(t, appTable(), plain)
	if !slices.Equal(p0.Paths, []string{"app/sub/c.txt"}) {
		t.Errorf("Paths = %v", p0.Paths)
	}
	if mustSelect(t, chmodParent, plain).Digest != p0.Digest {
		t.Error("parent mode counted without --parents")
	}
	if mustSelect(t, with(appTable(), "app/sub/c.txt", func(e *Entry) { e.Mode = 0o755 }), plain).Digest == p0.Digest {
		t.Error("file mode did not count")
	}

	q0 := mustSelect(t, appTable(), parents)
	if want := []string{"app", "app/sub", "app/sub/c.txt"}; !slices.Equal(q0.Paths, want) {
		t.Errorf("Paths with --parents = %v, want %v", q0.Paths, want)
	}
	if mustSelect(t, chmodParent, parents).Digest == q0.Digest {
		t.Error("parent mode ignored with --parents")
	}
	if mustSelect(t, with(appTable(), "app/a.txt", func(e *Entry) { e.Mode = 0o755 }), parents).Digest != q0.Digest {
		t.Error("a sibling counted with --parents")
	}
}

func TestSelectFollowsTrailingSymlink(t *testing.T) {
	tb := func(link, t1, t2 string) *Table {
		return selTable(
			selDir("app"),
			selLink("app/link", link),
			selFile("app/t1.txt", t1),
			selFile("app/t2.txt", t2),
			selDir("data"),
			selFile("data/d.txt", "d"),
			selLink("dlink", "data"),
		)
	}
	sel := Selector{Sources: []string{"app/link"}, Follow: true}
	base := mustSelect(t, tb("t1.txt", "same", "same"), sel)
	if !slices.Equal(base.Paths, []string{"app/t1.txt"}) {
		t.Errorf("Paths = %v, want the target", base.Paths)
	}
	if got := mustSelect(t, tb("t2.txt", "same", "same"), sel); got.Digest != base.Digest {
		t.Error("retarget to identical content changed the digest")
	}
	if got := mustSelect(t, tb("t1.txt", "changed", "same"), sel); got.Digest == base.Digest {
		t.Error("target content change kept the digest")
	}
	if got := mustSelect(t, tb("/app/t1.txt", "same", "same"), sel); got.Digest != base.Digest {
		t.Error("absolute link inside the context resolved differently")
	}

	// A directory reached through a symlink in the source path, and a
	// trailing symlink to a directory.
	viaDir := mustSelect(t, tb("t1.txt", "same", "same"), Selector{Sources: []string{"dlink/d.txt"}, Follow: true})
	if !slices.Equal(viaDir.Paths, []string{"data/d.txt"}) {
		t.Errorf("Paths via a linked directory = %v", viaDir.Paths)
	}
	toDir := mustSelect(t, tb("t1.txt", "same", "same"), Selector{Sources: []string{"dlink"}, Follow: true})
	if want := []string{"data", "data/d.txt"}; !slices.Equal(toDir.Paths, want) {
		t.Errorf("Paths of a linked directory = %v, want %v", toDir.Paths, want)
	}

	// Without Follow the link itself is selected.
	noFollow := mustSelect(t, tb("t1.txt", "same", "same"), Selector{Sources: []string{"app/link"}})
	if !slices.Equal(noFollow.Paths, []string{"app/link"}) {
		t.Errorf("Paths without follow = %v", noFollow.Paths)
	}

	// Dangling and looping links are not found.
	for _, bad := range []*Table{tb("missing.txt", "", ""), selTable(selLink("a", "b"), selLink("b", "a"))} {
		src := "app/link"
		if len(bad.Entries) == 3 {
			src = "a"
		}
		_, err := bad.Select(Selector{Sources: []string{src}, Follow: true}, nil, testLeaf)
		if !errors.Is(err, ErrSourceNotFound) {
			t.Errorf("Select(%s) err = %v, want ErrSourceNotFound", src, err)
		}
	}
}

func TestSelectInnerSymlinkNotFollowed(t *testing.T) {
	tb := func(link, outside string) *Table {
		return selTable(
			selDir("app"),
			selLink("app/link", link),
			selFile("outside.txt", outside),
			selFile("other.txt", "x"),
		)
	}
	sel := Selector{Sources: []string{"app"}, Follow: true}
	base := mustSelect(t, tb("../outside.txt", "one"), sel)
	if want := []string{"app", "app/link"}; !slices.Equal(base.Paths, want) {
		t.Errorf("Paths = %v, want %v", base.Paths, want)
	}
	if mustSelect(t, tb("../outside.txt", "two"), sel).Digest != base.Digest {
		t.Error("an inner symlink was followed")
	}
	if mustSelect(t, tb("../other.txt", "one"), sel).Digest == base.Digest {
		t.Error("an inner symlink retarget kept the digest")
	}
}

func TestSelectWildcardNamesCount(t *testing.T) {
	tb := func(extra ...Entry) *Table {
		return selTable(append([]Entry{
			selFile("a.json", "a"),
			selFile("b.json", "b"),
			selFile("other.txt", "o"),
			selDir("cfg"),
			selFile("cfg/c.json", "c"),
		}, extra...)...)
	}
	sel := Selector{Sources: []string{"*.json"}, Wildcard: true, Follow: true}
	base := mustSelect(t, tb(), sel)
	if want := []string{"a.json", "b.json"}; !slices.Equal(base.Paths, want) {
		t.Errorf("Paths = %v, want %v", base.Paths, want)
	}
	if mustSelect(t, with(tb(), "a.json", func(e *Entry) { e.Path = "c.json" }), sel).Digest == base.Digest {
		t.Error("renaming a match kept the digest")
	}
	if mustSelect(t, with(tb(), "a.json", func(e *Entry) { e.Mode = 0o600 }), sel).Digest == base.Digest {
		t.Error("chmod of a match kept the digest")
	}
	if mustSelect(t, tb(selFile("d.json", "d")), sel).Digest == base.Digest {
		t.Error("a new match kept the digest")
	}
	if mustSelect(t, with(tb(), "other.txt", func(e *Entry) { e.Content = sha256.Sum256([]byte("O")) }), sel).Digest != base.Digest {
		t.Error("a non-match changed the digest")
	}
	if mustSelect(t, tb(selFile("e.txt", "e")), sel).Digest != base.Digest {
		t.Error("a new non-match changed the digest")
	}

	// A matched directory brings its subtree.
	dirs := mustSelect(t, tb(), Selector{Sources: []string{"c?g"}, Wildcard: true, Follow: true})
	if want := []string{"cfg", "cfg/c.json"}; !slices.Equal(dirs.Paths, want) {
		t.Errorf("Paths of a matched directory = %v, want %v", dirs.Paths, want)
	}

	if _, err := tb().Select(Selector{Sources: []string{"[.json"}}, nil, testLeaf); err == nil {
		t.Error("a malformed pattern gave no error")
	}
}

func TestSelectExclude(t *testing.T) {
	sel := Selector{Sources: []string{"app"}, Exclude: []string{"*.log", "sub/skip"}, Follow: true}
	tb := func() *Table {
		return selTable(append(appTable().Entries[1:],
			selDir("app/sub/skip"),
			selFile("app/sub/skip/s.txt", "s"),
		)...)
	}
	base := mustSelect(t, tb(), sel)
	if want := []string{"app", "app/a.txt", "app/sub", "app/sub/c.txt"}; !slices.Equal(base.Paths, want) {
		t.Errorf("Paths = %v, want %v", base.Paths, want)
	}
	for _, p := range []string{"app/x.log", "app/sub/skip/s.txt"} {
		if mustSelect(t, with(tb(), p, func(e *Entry) { e.Content = sha256.Sum256([]byte("X")) }), sel).Digest != base.Digest {
			t.Errorf("excluded %s changed the digest", p)
		}
	}
	if mustSelect(t, with(tb(), "app/a.txt", func(e *Entry) { e.Content = sha256.Sum256([]byte("X")) }), sel).Digest == base.Digest {
		t.Error("an included file change kept the digest")
	}
	if mustSelect(t, with(tb(), "app/sub", func(e *Entry) { e.Mode = 0o700 }), sel).Digest == base.Digest {
		t.Error("a subdirectory mode change kept the digest")
	}

	// A single-file source is excluded by its own name.
	one := mustSelect(t, tb(), Selector{Sources: []string{"app/x.log", "app/a.txt"}, Exclude: []string{"*.log"}, Follow: true})
	if !slices.Equal(one.Paths, []string{"app/a.txt"}) {
		t.Errorf("Paths of excluded file source = %v", one.Paths)
	}
}

func TestSelectAddArchiveOpaque(t *testing.T) {
	tb := func(body string) *Table { return selTable(selFile("a.tar", body), selFile("b.txt", "b")) }
	sel := SelectorFor(&dockerfile.Copy{IsAdd: true, Sources: []string{"a.tar"}, Dest: "/t/"})
	base := mustSelect(t, tb("tar-1"), sel)
	if !slices.Equal(base.Paths, []string{"a.tar"}) || base.Unsupported {
		t.Errorf("Selection = %+v", base)
	}
	if mustSelect(t, tb("tar-2"), sel).Digest == base.Digest {
		t.Error("archive content change kept the digest")
	}

	// Remote sources select nothing and mark the selection unsupported.
	for _, src := range []string{"https://example.com/a.tar", "git@example.com:org/repo.git", "https://example.com/repo.git#main"} {
		remote := SelectorFor(&dockerfile.Copy{IsAdd: true, Sources: []string{src, "a.tar"}, Dest: "/t/"})
		got := mustSelect(t, tb("tar-1"), remote)
		if !got.Unsupported || !slices.Equal(got.Paths, []string{"a.tar"}) {
			t.Errorf("%s: Selection = %+v", src, got)
		}
	}
}

func TestSelectExpandsArgsInMemory(t *testing.T) {
	f, err := dockerfile.Parse("Dockerfile", []byte("FROM scratch\nARG SRC=app\nCOPY ${SRC} /x\n"))
	if err != nil {
		t.Fatal(err)
	}
	in := &f.Stages[0].Instructions[len(f.Stages[0].Instructions)-1]
	sel := SelectorFor(in.Copy)
	if !slices.Equal(sel.Sources, []string{"${SRC}"}) {
		t.Fatalf("Sources = %v, want as written", sel.Sources)
	}
	env := f.StageEnv(0, in, dockerfile.BuildOptions{})
	got, err := appTable().Select(sel, env.Expand, testLeaf)
	if err != nil {
		t.Fatal(err)
	}
	want := mustSelect(t, appTable(), Selector{Sources: []string{"app"}, Follow: true})
	if got.Digest != want.Digest || !slices.Equal(got.Paths, want.Paths) {
		t.Errorf("expanded selection = %+v, want %+v", got, want)
	}
	if !slices.Equal(sel.Sources, []string{"${SRC}"}) {
		t.Errorf("Select changed Sources to %v", sel.Sources)
	}

	// A missing source is reported as written, never expanded.
	other := f.StageEnv(0, in, dockerfile.BuildOptions{BuildArgs: map[string]string{"SRC": "synthetic-secret"}})
	_, err = appTable().Select(sel, other.Expand, testLeaf)
	if !errors.Is(err, ErrSourceNotFound) {
		t.Fatalf("err = %v, want ErrSourceNotFound", err)
	}
	if strings.Contains(err.Error(), "synthetic-secret") || !strings.Contains(err.Error(), "${SRC}") {
		t.Errorf("error %q must name the source as written only", err)
	}
}

func TestSelectRootModeIgnored(t *testing.T) {
	sel := Selector{Sources: []string{"."}, Follow: true}
	base := mustSelect(t, appTable(), sel)
	if slices.Contains(base.Paths, "") || len(base.Paths) != len(appTable().Entries)-1 {
		t.Errorf("Paths = %v", base.Paths)
	}
	for _, src := range []string{"./", "/", ""} {
		if got := mustSelect(t, appTable(), Selector{Sources: []string{src}, Follow: true}); got.Digest != base.Digest {
			t.Errorf("source %q selected differently from \".\"", src)
		}
	}
	if mustSelect(t, with(appTable(), "", func(e *Entry) { e.Mode = 0o700 }), sel).Digest != base.Digest {
		t.Error("root mode counted")
	}
	if mustSelect(t, with(appTable(), "other.txt", func(e *Entry) { e.Mode = 0o600 }), sel).Digest == base.Digest {
		t.Error("a file mode change kept the digest")
	}
}

func TestSelectorFor(t *testing.T) {
	c := &dockerfile.Copy{Sources: []string{"go.mod", "cmd/*.go"}, Dest: "/src/", Excludes: []string{"*_test.go"}, Parents: true}
	sel := SelectorFor(c)
	if !slices.Equal(sel.Sources, c.Sources) || !sel.Wildcard || !slices.Equal(sel.Exclude, c.Excludes) || !sel.Parents || !sel.Follow {
		t.Errorf("SelectorFor = %+v", sel)
	}
	sel.Sources[0] = "changed"
	sel.Exclude[0] = "changed"
	if c.Sources[0] != "go.mod" || c.Excludes[0] != "*_test.go" {
		t.Error("SelectorFor aliases the instruction's slices")
	}

	plain := SelectorFor(&dockerfile.Copy{Sources: []string{"app"}, Dest: "/app"})
	if plain.Wildcard || plain.Parents || plain.Exclude == nil || len(plain.Exclude) != 0 || !plain.Follow {
		t.Errorf("SelectorFor(plain) = %+v", plain)
	}

	heredoc := SelectorFor(&dockerfile.Copy{Heredoc: true, Dest: "/x"})
	if len(heredoc.Sources) != 0 {
		t.Errorf("heredoc Sources = %v", heredoc.Sources)
	}
	if s := mustSelect(t, appTable(), heredoc); len(s.Paths) != 0 {
		t.Errorf("heredoc Paths = %v", s.Paths)
	}
}
