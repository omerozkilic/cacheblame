package buildcontext

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/omerozkilic/cacheblame/internal/testutil/ctxgen"
)

var fixedNow = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func chmod(t *testing.T, root, rel string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(filepath.Join(root, filepath.FromSlash(rel)), mode); err != nil {
		t.Fatal(err)
	}
}

func scan(t *testing.T, root string, opt ScanOptions) (*Table, Stats) {
	t.Helper()
	if opt.Now == nil {
		opt.Now = fixedNow
	}
	tbl, st, err := Scan(context.Background(), root, opt)
	if err != nil {
		t.Fatal(err)
	}
	return tbl, st
}

func paths(t *Table) []string {
	var out []string
	for _, e := range t.Entries {
		out = append(out, e.Path)
	}
	return out
}

func find(t *testing.T, tbl *Table, p string) Entry {
	t.Helper()
	for _, e := range tbl.Entries {
		if e.Path == p {
			return e
		}
	}
	t.Fatalf("no entry %q in %q", p, paths(tbl))
	return Entry{}
}

func TestScanRecordsTypesModesLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("modes and symlinks are not settable on Windows")
	}
	root := t.TempDir()
	writeFile(t, root, "f.txt", "hello")
	writeFile(t, root, "exec.sh", "#!/bin/sh\n")
	writeFile(t, root, "suid", "s")
	writeFile(t, root, "d/x", "x")
	if err := os.Mkdir(filepath.Join(root, "e"), 0o755); err != nil {
		t.Fatal(err)
	}
	chmod(t, root, "f.txt", 0o644)
	chmod(t, root, "exec.sh", 0o755)
	chmod(t, root, "suid", 0o755|os.ModeSetuid)
	chmod(t, root, "d", 0o750)
	chmod(t, root, "e", 0o755)
	if err := os.Symlink("f.txt", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", filepath.Join(root, "dangling")); err != nil {
		t.Fatal(err)
	}

	tbl, st := scan(t, root, ScanOptions{GOOS: "linux"})

	want := []string{"", "d", "d/x", "dangling", "e", "exec.sh", "f.txt", "link", "suid"}
	if got := paths(tbl); !reflect.DeepEqual(got, want) {
		t.Fatalf("paths = %q, want %q", got, want)
	}
	if !tbl.ModesReliable {
		t.Error("ModesReliable = false on linux")
	}
	if !tbl.ScanStart.Equal(fixedNow()) {
		t.Errorf("ScanStart = %v, want %v", tbl.ScanStart, fixedNow())
	}

	tests := []struct {
		path string
		typ  EntryType
		mode uint16
		size int64
		body string
		link string
	}{
		{"", TypeDir, 0, 0, "", ""},
		{"d", TypeDir, 0o750, 0, "", ""},
		{"d/x", TypeFile, 0o644, 1, "x", ""},
		{"dangling", TypeSymlink, 0, 0, "", "missing"},
		{"e", TypeDir, 0o755, 0, "", ""},
		{"exec.sh", TypeFile, 0o755, 10, "#!/bin/sh\n", ""},
		{"f.txt", TypeFile, 0o644, 5, "hello", ""},
		{"link", TypeSymlink, 0, 0, "", "f.txt"},
		{"suid", TypeFile, 0o4755, 1, "s", ""},
	}
	for _, tt := range tests {
		e := find(t, tbl, tt.path)
		if e.Type != tt.typ || e.Mode != tt.mode || e.Size != tt.size || e.Link != tt.link {
			t.Errorf("%q: type %v mode %#o size %d link %q, want %v %#o %d %q",
				tt.path, e.Type, e.Mode, e.Size, e.Link, tt.typ, tt.mode, tt.size, tt.link)
		}
		var wantContent [32]byte
		if tt.typ == TypeFile {
			wantContent = sha256.Sum256([]byte(tt.body))
		}
		if e.Content != wantContent {
			t.Errorf("%q: content %x, want %x", tt.path, e.Content, wantContent)
		}
	}
	if st.Files != 4 || st.Dirs != 2 || st.Hashed != 4 || st.Bytes != 17 {
		t.Errorf("stats = %+v, want 4 files, 2 dirs, 4 hashed, 17 bytes", st)
	}
}

func TestScanAppliesIgnore(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.txt", "a")
	writeFile(t, root, "secret.txt", "s")
	writeFile(t, root, "build/out.bin", "o")
	writeFile(t, root, "build/keep.txt", "k")
	writeFile(t, root, "build/sub/deep.txt", "d")

	tests := []struct {
		name, ignore string
		want         []string
	}{
		{"excluded directory not walked", "secret.txt\nbuild\n", []string{"", "a.txt"}},
		{"re-include inside excluded directory", "secret.txt\nbuild\n!build/keep.txt\n", []string{"", "a.txt", "build", "build/keep.txt"}},
		{"re-include deep inside excluded directory", "build\n!build/sub/deep.txt\n", []string{"", "a.txt", "build", "build/sub", "build/sub/deep.txt", "secret.txt"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ig, err := LoadIgnore(".dockerignore", []byte(tt.ignore))
			if err != nil {
				t.Fatal(err)
			}
			tbl, _ := scan(t, root, ScanOptions{Ignore: ig})
			if got := paths(tbl); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("paths = %q, want %q", got, tt.want)
			}
		})
	}
}

// stripVolatile zeroes the fields that legitimately change when only times or
// owners change.
func stripVolatile(tbl *Table) []Entry {
	out := make([]Entry, len(tbl.Entries))
	for i, e := range tbl.Entries {
		e.ModTime = time.Time{}
		e.stat = statKey{}
		out[i] = e
	}
	return out
}

func TestScanIgnoresTimesAndOwners(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.txt", "a")
	writeFile(t, root, "dir/b.txt", "b")

	before, _ := scan(t, root, ScanOptions{})

	old := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	for _, rel := range []string{"a.txt", "dir/b.txt", "dir"} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
		if os.Getuid() == 0 {
			if err := os.Lchown(p, 4242, 4242); err != nil {
				t.Fatal(err)
			}
		}
	}

	after, _ := scan(t, root, ScanOptions{})
	if !reflect.DeepEqual(stripVolatile(before), stripVolatile(after)) {
		t.Errorf("tables differ after chtimes/chown:\nbefore %+v\nafter  %+v", stripVolatile(before), stripVolatile(after))
	}
	if !find(t, after, "a.txt").ModTime.Equal(old) {
		t.Errorf("ModTime = %v, want %v", find(t, after, "a.txt").ModTime, old)
	}
}

func TestScanPathsSlashSeparated(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a/b/c.txt", "c")

	tbl, _ := scan(t, root, ScanOptions{})
	want := []string{"", "a", "a/b", "a/b/c.txt"}
	if got := paths(tbl); !reflect.DeepEqual(got, want) {
		t.Fatalf("paths = %q, want %q", got, want)
	}
	for _, e := range tbl.Entries {
		if strings.Contains(e.Path, `\`) {
			t.Errorf("path %q contains a backslash", e.Path)
		}
	}
}

func TestScanModesUnreliableOnWindows(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.txt", "a")

	win, _ := scan(t, root, ScanOptions{GOOS: "windows"})
	if win.ModesReliable {
		t.Error(`GOOS "windows": ModesReliable = true`)
	}
	if win.XattrsRecorded {
		t.Error(`GOOS "windows": XattrsRecorded = true`)
	}
	lin, _ := scan(t, root, ScanOptions{GOOS: "linux"})
	if !lin.ModesReliable {
		t.Error(`GOOS "linux": ModesReliable = false`)
	}
	dar, _ := scan(t, root, ScanOptions{GOOS: "darwin"})
	if dar.XattrsRecorded {
		t.Error(`GOOS "darwin": XattrsRecorded = true`)
	}
}

func TestScanParallelEqualsSerial(t *testing.T) {
	root := t.TempDir()
	if err := ctxgen.Generate(root, 2000, 1); err != nil {
		t.Fatal(err)
	}
	serial, sst := scan(t, root, ScanOptions{Workers: 1})
	parallel, pst := scan(t, root, ScanOptions{Workers: 8})
	if !reflect.DeepEqual(serial, parallel) {
		t.Fatal("serial and parallel tables differ")
	}
	if sst != pst {
		t.Errorf("stats differ: serial %+v, parallel %+v", sst, pst)
	}
	if sst.Files != 2000 || sst.Hashed != 2000 {
		t.Errorf("stats = %+v, want 2000 files hashed", sst)
	}
}

func TestScanHonoursCancellation(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.txt", "a")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := Scan(ctx, root, ScanOptions{}); err == nil {
		t.Fatal("Scan with a canceled context succeeded")
	}
}

func TestScanRootMustBeDirectory(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.txt", "a")
	if _, _, err := Scan(context.Background(), filepath.Join(root, "a.txt"), ScanOptions{}); err == nil {
		t.Fatal("Scan of a file succeeded")
	}
	if _, _, err := Scan(context.Background(), filepath.Join(root, "missing"), ScanOptions{}); err == nil {
		t.Fatal("Scan of a missing directory succeeded")
	}
}

func TestKeepXattr(t *testing.T) {
	tests := map[string]bool{
		"user.comment":            true,
		"security.capability":     true,
		"security.selinux":        false,
		"security.ima":            false,
		"trusted.overlay.opaque":  false,
		"system.posix_acl_access": false,
		"com.apple.quarantine":    false,
	}
	for name, want := range tests {
		if got := keepXattr(name); got != want {
			t.Errorf("keepXattr(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestXattrDigestSortedAndFramed(t *testing.T) {
	a := xattrDigest(map[string][]byte{"user.a": []byte("1"), "user.b": []byte("2")})
	b := xattrDigest(map[string][]byte{"user.b": []byte("2"), "user.a": []byte("1")})
	if a != b {
		t.Error("digest depends on map order")
	}
	// Moving a byte between name and value must change the digest.
	c := xattrDigest(map[string][]byte{"user.a1": []byte(""), "user.b": []byte("2")})
	if a == c {
		t.Error("name/value boundary not framed")
	}
}
