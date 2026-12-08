package buildcontext

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/moby/patternmatcher/ignorefile"
)

func FuzzLoadIgnore(f *testing.F) {
	seeds, err := filepath.Glob(filepath.Join("testdata", "*.dockerignore"))
	if err != nil {
		f.Fatal(err)
	}
	for _, s := range seeds {
		src, err := os.ReadFile(s)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(src)
	}

	f.Fuzz(func(t *testing.T, src []byte) {
		want, readErr := ignorefile.ReadAll(bytes.NewReader(src))
		ig, err := LoadIgnore(".dockerignore", src)
		if err != nil {
			return // ReadAll or the pattern compiler rejected the input
		}
		if readErr != nil {
			t.Fatalf("LoadIgnore succeeded but ReadAll failed: %v", readErr)
		}
		if len(ig.Patterns) != len(want) {
			t.Fatalf("len(Patterns) = %d, ReadAll returned %d", len(ig.Patterns), len(want))
		}
		for i, p := range ig.Patterns {
			if p.Text != want[i] {
				t.Fatalf("Patterns[%d].Text = %q, ReadAll = %q", i, p.Text, want[i])
			}
			if p.Line < 1 || p.Line > len(ig.Lines) {
				t.Fatalf("Patterns[%d].Line = %d outside 1..%d", i, p.Line, len(ig.Lines))
			}
		}
		if ig.LastLine() != len(ig.Lines) {
			t.Fatalf("LastLine() = %d, len(Lines) = %d", ig.LastLine(), len(ig.Lines))
		}
		_, _ = ig.Excluded("a/b/c")
	})
}
