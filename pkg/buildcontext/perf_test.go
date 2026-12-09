package buildcontext

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/omerozkilic/cacheblame/internal/testutil/ctxgen"
)

const perfFiles = 50_000

// perfContext generates the 50k-file context and waits until its newest
// file has left the hash cache's racy window.
func perfContext(tb testing.TB) string {
	tb.Helper()
	root := tb.TempDir()
	if err := ctxgen.Generate(root, perfFiles, 1); err != nil {
		tb.Fatal(err)
	}
	var newest int64
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		k := sysStat(fi)
		newest = max(newest, k.mtime, k.ctime)
		return nil
	})
	if err != nil {
		tb.Fatal(err)
	}
	if wait := time.Until(time.Unix(0, newest).Add(2100 * time.Millisecond)); wait > 0 {
		time.Sleep(wait)
	}
	return root
}

func timedScan(tb testing.TB, root string, c *HashCache) (Stats, time.Duration) {
	tb.Helper()
	start := time.Now()
	_, st, err := Scan(context.Background(), root, ScanOptions{Cache: c})
	if err != nil {
		tb.Fatal(err)
	}
	return st, time.Since(start)
}

// TestPerfWarm50k is the definition-of-done check for the hash cache: a
// warm scan of 50 000 files rehashes nothing and takes well under 3 s.
func TestPerfWarm50k(t *testing.T) {
	if os.Getenv("CACHEBLAME_PERF") != "1" {
		t.Skip("set CACHEBLAME_PERF=1 to run the 50k-file performance check")
	}
	root, dir := perfContext(t), t.TempDir()

	c, err := OpenHashCache(dir, root, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	st, cold := timedScan(t, root, c)
	t.Logf("cold scan: %d files, %d hashed, %d MiB in %v", st.Files, st.Hashed, st.Bytes>>20, cold)
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}

	if c, err = OpenHashCache(dir, root, time.Now); err != nil {
		t.Fatal(err)
	}
	st, elapsed := timedScan(t, root, c)
	t.Logf("warm scan: %d files, %d hashed, %d cache hits in %v", st.Files, st.Hashed, st.CacheHits, elapsed)
	if st.CacheBypassed || st.Hashed != 0 || st.CacheHits != perfFiles {
		t.Errorf("warm scan stats = %+v, want 0 hashed and %d cache hits", st, perfFiles)
	}
	if elapsed >= 3*time.Second {
		t.Errorf("warm scan took %v, want < 3s", elapsed)
	}
}

func benchmarkScan50k(b *testing.B, warm bool) {
	root := perfContext(b)
	dir := b.TempDir()
	if warm {
		c, err := OpenHashCache(dir, root, time.Now)
		if err != nil {
			b.Fatal(err)
		}
		timedScan(b, root, c)
		if err := c.Save(); err != nil {
			b.Fatal(err)
		}
	}
	for b.Loop() {
		var c *HashCache
		if warm {
			var err error
			if c, err = OpenHashCache(dir, root, time.Now); err != nil {
				b.Fatal(err)
			}
		}
		timedScan(b, root, c)
	}
	b.ReportMetric(float64(perfFiles)*float64(b.N)/b.Elapsed().Seconds(), "files/s")
}

// BenchmarkScanWarm50k measures a scan answered by the hash cache
// (informational).
func BenchmarkScanWarm50k(b *testing.B) { benchmarkScan50k(b, true) }

// BenchmarkScanCold50k measures a scan that hashes every file
// (informational).
func BenchmarkScanCold50k(b *testing.B) { benchmarkScan50k(b, false) }
