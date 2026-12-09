package buildx

import (
	"os"
	"path"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"
)

// localStateFS loads testdata/localstate into a MapFS with the given
// modification times (git does not keep mtimes).
func localStateFS(t *testing.T, mtimes map[string]time.Time) fstest.MapFS {
	t.Helper()
	fsys := fstest.MapFS{}
	for name, mt := range mtimes {
		data, err := os.ReadFile(filepath.Join("testdata", "localstate", filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		fsys[name] = &fstest.MapFile{Data: data, Mode: 0o644, ModTime: mt}
	}
	return fsys
}

func TestNewestLocalRef(t *testing.T) {
	base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	dir := path.Join("cb-builder", "cb-builder0")
	fsys := localStateFS(t, map[string]time.Time{
		path.Join(dir, "aaaaaaaaaaaaaaaaaaaaaaaa1"): base.Add(1 * time.Minute),
		path.Join(dir, "bbbbbbbbbbbbbbbbbbbbbbbb2"): base.Add(3 * time.Minute),
		path.Join(dir, "cccccccccccccccccccccccc3"): base.Add(2 * time.Minute),
	})
	// Files that are not refs are ignored.
	fsys[path.Join(dir, ".tmp-ref123")] = &fstest.MapFile{Data: []byte("{}"), ModTime: base.Add(time.Hour)}
	fsys[path.Join(dir, "subdir", "x")] = &fstest.MapFile{Data: []byte("{}"), ModTime: base.Add(time.Hour)}

	got, err := NewestLocalRef(fsys, "cb-builder", "cb-builder0", base)
	if err != nil {
		t.Fatal(err)
	}
	if got != "bbbbbbbbbbbbbbbbbbbbbbbb2" {
		t.Errorf("NewestLocalRef = %q, want the newest ref", got)
	}

	got, err = NewestLocalRef(fsys, "cb-builder", "cb-builder0", base.Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Errorf("NewestLocalRef after every ref = %q, want empty", got)
	}

	got, err = NewestLocalRef(fsys, "other", "node", base)
	if err != nil {
		t.Fatalf("missing builder directory: %v, want no error", err)
	}
	if got != "" {
		t.Errorf("NewestLocalRef for a missing builder = %q, want empty", got)
	}
}

func TestNewestLocalRefSameTimeIsDeterministic(t *testing.T) {
	mt := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	dir := path.Join("cb-builder", "cb-builder0")
	fsys := localStateFS(t, map[string]time.Time{
		path.Join(dir, "aaaaaaaaaaaaaaaaaaaaaaaa1"): mt,
		path.Join(dir, "cccccccccccccccccccccccc3"): mt,
	})
	got, err := NewestLocalRef(fsys, "cb-builder", "cb-builder0", mt)
	if err != nil {
		t.Fatal(err)
	}
	if got != "cccccccccccccccccccccccc3" {
		t.Errorf("NewestLocalRef = %q, want the greatest name on a tie", got)
	}
}

func TestNewestLocalRefRejectsBadNames(t *testing.T) {
	fsys := fstest.MapFS{}
	for _, b := range [][2]string{{"..", "x"}, {"a/b", "x"}, {"a", ""}, {"", "x"}, {"a", "."}} {
		if _, err := NewestLocalRef(fsys, b[0], b[1], time.Time{}); err == nil {
			t.Errorf("NewestLocalRef(%q, %q): want an error", b[0], b[1])
		}
	}
}
