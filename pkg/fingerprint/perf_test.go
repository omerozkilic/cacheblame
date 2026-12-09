package fingerprint

import (
	"context"
	"io"
	"os"
	"testing"
	"time"

	"github.com/omerozkilic/cacheblame/internal/testutil/ctxgen"
	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
)

const perfFiles = 50_000

// perfDockerfile copies the whole context and parts of it, so Build computes
// selection digests over every file.
const perfDockerfile = "FROM busybox:1.37\nCOPY src /src\nCOPY *.md /docs/\nCOPY . /app\nRUN true\n"

// TestPerfFingerprint50k checks that a warm scan, the selection digests,
// Build and Encode of a 50 000-file context take well under 3 s.
func TestPerfFingerprint50k(t *testing.T) {
	if os.Getenv("CACHEBLAME_PERF") != "1" {
		t.Skip("set CACHEBLAME_PERF=1 to run the 50k-file performance check")
	}
	root, dir := t.TempDir(), t.TempDir()
	if err := ctxgen.Generate(root, perfFiles, 1); err != nil {
		t.Fatal(err)
	}
	// Let the newest file leave the hash cache's racy window.
	time.Sleep(2100 * time.Millisecond)

	scan := func() *buildcontext.Table {
		c, err := buildcontext.OpenHashCache(dir, root, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		tbl, _, err := buildcontext.Scan(context.Background(), root, buildcontext.ScanOptions{Cache: c})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Save(); err != nil {
			t.Fatal(err)
		}
		return tbl
	}
	scan() // cold: fills the hash cache

	start := time.Now()
	in := inlineInput(t, perfDockerfile, dockerfile.BuildOptions{})
	in.Table = scan()
	fp, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if err := Encode(io.Discard, fp); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	t.Logf("warm scan + Build + Encode of %d files: %v", fp.Context.Count, elapsed)
	if s := stepOf(t, fp, 4).Inputs.Selection; s == nil || s.Digest == "" {
		t.Fatalf("COPY . selection = %+v", s)
	}
	if elapsed >= 3*time.Second {
		t.Errorf("took %v, want < 3s", elapsed)
	}
}
