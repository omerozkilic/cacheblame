// Package golden compares test output with golden files.
//
// Run tests with -update to rewrite the golden files from the current output:
//
//	go test ./... -update
package golden

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden files")

// Assert compares got with the content of the golden file at path. With
// -update it first writes got to path, creating parent directories. On
// mismatch it fails the test with the first differing line.
func Assert(t testing.TB, path string, got []byte) {
	t.Helper()
	assert(t, path, got, *update)
}

func assert(t testing.TB, path string, got []byte, update bool) {
	t.Helper()
	if update {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatalf("golden: %v", err)
			return
		}
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatalf("golden: %v", err)
			return
		}
	}
	want, err := os.ReadFile(path) //nolint:gosec // path is chosen by the calling test
	if err != nil {
		t.Fatalf("golden: %v (run with -update to create it)", err)
		return
	}
	if bytes.Equal(got, want) {
		return
	}
	line, wantLine, gotLine := firstDiff(string(want), string(got))
	t.Fatalf("golden: output differs from %s at line %d\nwant: %s\n got: %s\n(run with -update to rewrite it)",
		path, line, wantLine, gotLine)
}

// firstDiff returns the 1-based number of the first differing line and the
// quoted want and got lines at that position.
func firstDiff(want, got string) (line int, wantLine, gotLine string) {
	w := strings.Split(want, "\n")
	g := strings.Split(got, "\n")
	for i := 0; ; i++ {
		wl, wok := lineAt(w, i)
		gl, gok := lineAt(g, i)
		if wl != gl || wok != gok {
			return i + 1, wl, gl
		}
	}
}

func lineAt(lines []string, i int) (string, bool) {
	if i >= len(lines) {
		return "<end of file>", false
	}
	return fmt.Sprintf("%q", lines[i]), true
}
