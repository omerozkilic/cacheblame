// Package ctxgen writes synthetic, repository-like build contexts for tests
// and benchmarks. The same seed always produces the same tree.
package ctxgen

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
)

const (
	filesPerDir = 2.7
	// medianSize is the median of the log-normal file-size distribution.
	medianSize = 4096
	sizeSigma  = 1.2
	maxSmall   = 256 << 10
	// One file in largeEvery is at least 1 MiB.
	largeEvery = 1000
	maxDepth   = 8
)

var (
	dirWords  = []string{"src", "pkg", "internal", "cmd", "lib", "api", "web", "docs", "test", "util", "core", "model", "store", "assets", "config"}
	fileWords = []string{"main", "index", "server", "client", "handler", "types", "util", "readme", "config", "schema", "service", "routes", "app", "helpers"}
	exts      = []string{".go", ".js", ".ts", ".json", ".md", ".yaml", ".py", ".txt", ".css", ".html"}
)

// Generate writes files regular files below dir (created if missing), spread
// over about files/2.7 directories. Sizes are log-normal around 4 KiB with a
// few files of at least 1 MiB. Contents are pseudo-random bytes derived from
// seed.
func Generate(dir string, files int, seed int64) error {
	r := rand.New(rand.NewPCG(uint64(seed), 0x63616368656c616d)) //nolint:gosec // deterministic test data, not security

	ndirs := int(math.Ceil(float64(files) / filesPerDir))
	if ndirs < 1 {
		ndirs = 1
	}
	dirs := []string{""} // the context root counts as a directory
	depth := map[string]int{"": 0}
	for len(dirs) < ndirs {
		parent := dirs[r.IntN(len(dirs))]
		if depth[parent] >= maxDepth {
			continue
		}
		name := fmt.Sprintf("%s%d", dirWords[r.IntN(len(dirWords))], len(dirs))
		d := filepath.Join(parent, name)
		dirs = append(dirs, d)
		depth[d] = depth[parent] + 1
	}
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil { //nolint:gosec // build contexts are world-readable
			return err
		}
	}

	var buf []byte
	for i := 0; i < files; i++ {
		// Every directory gets a file first, so none stays empty.
		d := dirs[i%len(dirs)]
		if i >= len(dirs) {
			d = dirs[r.IntN(len(dirs))]
		}
		name := fmt.Sprintf("%s%d%s", fileWords[r.IntN(len(fileWords))], i, exts[r.IntN(len(exts))])

		size := int(math.Exp(math.Log(medianSize) + sizeSigma*r.NormFloat64()))
		if size > maxSmall {
			size = maxSmall
		}
		if i%largeEvery == largeEvery/2 {
			size = 1<<20 + r.IntN(1<<20)
		}
		if cap(buf) < size {
			buf = make([]byte, size)
		}
		b := buf[:size]
		fill(r, b)
		if err := os.WriteFile(filepath.Join(dir, d, name), b, 0o644); err != nil { //nolint:gosec // test data
			return err
		}
	}
	return nil
}

func fill(r *rand.Rand, b []byte) {
	i := 0
	for ; i+8 <= len(b); i += 8 {
		binary.LittleEndian.PutUint64(b[i:], r.Uint64())
	}
	if i < len(b) {
		var tail [8]byte
		binary.LittleEndian.PutUint64(tail[:], r.Uint64())
		copy(b[i:], tail[:])
	}
}
