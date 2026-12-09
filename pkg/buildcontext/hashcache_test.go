package buildcontext

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"
)

// safeNow is a clock far enough ahead that no freshly written file is in the
// racy window.
func safeNow() time.Time { return time.Now().Add(time.Hour) }

func skipWithoutInodes(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("no inodes or ctime: the hash cache bypasses itself")
	}
}

func openCache(t *testing.T, dir, root string, now func() time.Time) *HashCache {
	t.Helper()
	c, err := OpenHashCache(dir, root, now)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func save(t *testing.T, c *HashCache) {
	t.Helper()
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
}

func cacheFile(dir, root string) string {
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(dir, hex.EncodeToString(sum[:])+".bin")
}

// warm scans root once with a fresh cache in dir and saves it.
func warm(t *testing.T, dir, root string) {
	t.Helper()
	c := openCache(t, dir, root, safeNow)
	_, st := scan(t, root, ScanOptions{Cache: c, Now: safeNow})
	if st.Hashed == 0 || st.CacheHits != 0 {
		t.Fatalf("cold scan: %+v", st)
	}
	save(t, c)
}

// tick waits long enough for the next change to get a new ctime on file
// systems with coarse timestamps.
func tick() { time.Sleep(20 * time.Millisecond) }

func TestCacheDir(t *testing.T) {
	got, err := CacheDir(func() (string, error) { return filepath.FromSlash("/c"), nil })
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(filepath.FromSlash("/c"), "cacheblame", "hashcache"); got != want {
		t.Errorf("CacheDir = %q, want %q", got, want)
	}
	boom := errors.New("boom")
	if _, err := CacheDir(func() (string, error) { return "", boom }); !errors.Is(err, boom) {
		t.Errorf("err = %v, want %v", err, boom)
	}
}

func TestHashCacheHit(t *testing.T) {
	skipWithoutInodes(t)
	root, dir := t.TempDir(), t.TempDir()
	writeFile(t, root, "a.txt", "alpha")
	writeFile(t, root, "d/b.txt", "beta")

	c := openCache(t, dir, root, safeNow)
	cold, st := scan(t, root, ScanOptions{Cache: c, Now: safeNow})
	if st.Hashed != 2 || st.CacheHits != 0 || st.CacheBypassed {
		t.Fatalf("cold: %+v", st)
	}
	save(t, c)

	c = openCache(t, dir, root, safeNow)
	hot, st := scan(t, root, ScanOptions{Cache: c, Now: safeNow})
	if st.Hashed != 0 || st.CacheHits != 2 || st.Bytes != 0 {
		t.Fatalf("warm: %+v", st)
	}
	if !reflect.DeepEqual(cold.Entries, hot.Entries) {
		t.Errorf("warm table differs from cold table")
	}
}

func TestHashCacheContentChangeSameSize(t *testing.T) {
	skipWithoutInodes(t)
	root, dir := t.TempDir(), t.TempDir()
	writeFile(t, root, "f", "hello")
	warm(t, dir, root)

	p := filepath.Join(root, "f")
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	tick()
	writeFile(t, root, "f", "HELLO")
	if err := os.Chtimes(p, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}

	c := openCache(t, dir, root, safeNow)
	tbl, st := scan(t, root, ScanOptions{Cache: c, Now: safeNow})
	if st.Hashed != 1 || st.CacheHits != 0 {
		t.Fatalf("stats: %+v", st)
	}
	if got, want := find(t, tbl, "f").Content, sha256.Sum256([]byte("HELLO")); got != want {
		t.Errorf("stale content digest reused")
	}
}

func TestHashCacheRestoredMtimeDetectedByCtime(t *testing.T) {
	skipWithoutInodes(t)
	root, dir := t.TempDir(), t.TempDir()
	writeFile(t, root, "f", "hello")
	warm(t, dir, root)

	p := filepath.Join(root, "f")
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	tick()
	// Same size, same mtime: only the ctime moves.
	if err := os.Chtimes(p, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	c := openCache(t, dir, root, safeNow)
	_, st := scan(t, root, ScanOptions{Cache: c, Now: safeNow})
	if st.Hashed != 1 || st.CacheHits != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestHashCacheRacyWindow(t *testing.T) {
	skipWithoutInodes(t)
	root, dir := t.TempDir(), t.TempDir()
	writeFile(t, root, "f", "hello")
	fi, err := os.Stat(filepath.Join(root, "f"))
	if err != nil {
		t.Fatal(err)
	}
	racy := func() time.Time { return fi.ModTime().Add(time.Second) }

	// Not stored: a scan inside the racy window leaves nothing to reuse.
	c := openCache(t, dir, root, racy)
	scan(t, root, ScanOptions{Cache: c, Now: racy})
	save(t, c)
	c = openCache(t, dir, root, safeNow)
	if _, st := scan(t, root, ScanOptions{Cache: c, Now: safeNow}); st.Hashed != 1 || st.CacheHits != 0 {
		t.Fatalf("racy entry was stored: %+v", st)
	}
	save(t, c)

	// Not reused: a stored entry is distrusted inside the racy window.
	c = openCache(t, dir, root, racy)
	if _, st := scan(t, root, ScanOptions{Cache: c, Now: racy}); st.Hashed != 1 || st.CacheHits != 0 {
		t.Fatalf("racy entry was reused: %+v", st)
	}
}

func TestHashCacheFileChangedDuringRead(t *testing.T) {
	skipWithoutInodes(t)
	root, dir := t.TempDir(), t.TempDir()
	writeFile(t, root, "f", "hello")

	c := openCache(t, dir, root, safeNow)
	var once sync.Once
	c.afterRead = func(name string) {
		once.Do(func() {
			f, err := os.OpenFile(name, os.O_APPEND|os.O_WRONLY, 0) //nolint:gosec // test file
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = f.WriteString(" world")
			_ = f.Close()
		})
	}
	tbl, _ := scan(t, root, ScanOptions{Cache: c, Now: safeNow})
	e := find(t, tbl, "f")
	if e.Content != sha256.Sum256([]byte("hello world")) || e.Size != int64(len("hello world")) {
		t.Errorf("entry does not describe the new content: size %d", e.Size)
	}
	save(t, c)

	c = openCache(t, dir, root, safeNow)
	if _, st := scan(t, root, ScanOptions{Cache: c, Now: safeNow}); st.Hashed != 1 || st.CacheHits != 0 {
		t.Fatalf("entry changed during read was stored: %+v", st)
	}
}

func TestHashCacheBypassedWithoutInode(t *testing.T) {
	skipWithoutInodes(t)
	root, dir := t.TempDir(), t.TempDir()
	writeFile(t, root, "a", "alpha")
	writeFile(t, root, "b", "beta")
	warm(t, dir, root)

	c := openCache(t, dir, root, safeNow)
	_, st := scan(t, root, ScanOptions{Cache: c, Now: safeNow, GOOS: "windows"})
	if !st.CacheBypassed || st.Hashed != 2 || st.CacheHits != 0 {
		t.Fatalf("stats: %+v", st)
	}
	// A bypassed scan leaves the stored cache as it was.
	save(t, c)
	c = openCache(t, dir, root, safeNow)
	if _, st := scan(t, root, ScanOptions{Cache: c, Now: safeNow}); st.CacheHits != 2 {
		t.Fatalf("cache lost after a bypassed scan: %+v", st)
	}
}

func TestHashCacheCorruptFileIgnored(t *testing.T) {
	skipWithoutInodes(t)
	root, dir := t.TempDir(), t.TempDir()
	writeFile(t, root, "a", "alpha")
	writeFile(t, root, "b", "beta")
	warm(t, dir, root)
	name := cacheFile(dir, root)
	good, err := os.ReadFile(name) //nolint:gosec // test file
	if err != nil {
		t.Fatal(err)
	}

	patch := func(off int, b ...byte) []byte {
		out := bytes.Clone(good)
		copy(out[off:], b)
		return out
	}
	cases := map[string][]byte{
		"empty":         {},
		"truncated":     good[:len(good)-5],
		"header only":   good[:8],
		"wrong magic":   patch(0, 'X'),
		"newer version": patch(5, 2),
		"wrong algo":    patch(8, 'm', 'd', '5'),
		"huge count":    patch(13, 0xff, 0xff, 0xff, 0xff),
	}
	for name2, data := range cases {
		t.Run(name2, func(t *testing.T) {
			if err := os.WriteFile(name, data, 0o600); err != nil {
				t.Fatal(err)
			}
			c, err := OpenHashCache(dir, root, safeNow)
			if err != nil {
				t.Fatalf("OpenHashCache: %v", err)
			}
			if _, st := scan(t, root, ScanOptions{Cache: c, Now: safeNow}); st.Hashed != 2 || st.CacheHits != 0 {
				t.Errorf("stats: %+v", st)
			}
		})
	}
}

func TestHashCacheDropsUnseenAndPrunes(t *testing.T) {
	skipWithoutInodes(t)
	root, dir := t.TempDir(), t.TempDir()
	writeFile(t, root, "a", "alpha")
	writeFile(t, root, "b", "beta")
	warm(t, dir, root)

	if err := os.Remove(filepath.Join(root, "b")); err != nil {
		t.Fatal(err)
	}
	c := openCache(t, dir, root, safeNow)
	scan(t, root, ScanOptions{Cache: c, Now: safeNow})
	save(t, c)
	if c = openCache(t, dir, root, safeNow); len(c.entries) != 1 || c.entries["a"] == (cacheEntry{}) {
		t.Fatalf("unseen entry kept: %d entries", len(c.entries))
	}

	// Without a scan, Save keeps entries used within the last 30 days.
	day := 24 * time.Hour
	later := func(d time.Duration) func() time.Time {
		return func() time.Time { return safeNow().Add(d) }
	}
	c = openCache(t, dir, root, later(29*day))
	save(t, c)
	if c = openCache(t, dir, root, safeNow); len(c.entries) != 1 {
		t.Fatalf("entry used 29 days ago pruned")
	}
	c = openCache(t, dir, root, later(31*day))
	save(t, c)
	if c = openCache(t, dir, root, safeNow); len(c.entries) != 0 {
		t.Fatalf("entry unused for 31 days kept")
	}
}

type failingWriter struct{ n int }

func (w *failingWriter) Write(p []byte) (int, error) {
	if len(p) > w.n {
		n := w.n
		w.n = 0
		return n, errors.New("disk full")
	}
	w.n -= len(p)
	return len(p), nil
}

func TestHashCacheAtomicWrite(t *testing.T) {
	skipWithoutInodes(t)
	root, dir := t.TempDir(), t.TempDir()
	writeFile(t, root, "a", "alpha")
	warm(t, dir, root)
	name := cacheFile(dir, root)
	before, err := os.ReadFile(name) //nolint:gosec // test file
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, root, "b", "beta")
	c := openCache(t, dir, root, safeNow)
	scan(t, root, ScanOptions{Cache: c, Now: safeNow})
	c.wrap = func(io.Writer) io.Writer { return &failingWriter{n: 10} }
	if err := c.Save(); err == nil {
		t.Fatal("Save succeeded with a failing writer")
	}
	after, err := os.ReadFile(name) //nolint:gosec // test file
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("cache file changed by a failed Save")
	}
	des, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(des) != 1 {
		var names []string
		for _, de := range des {
			names = append(names, de.Name())
		}
		t.Errorf("leftover files: %q", names)
	}
}
