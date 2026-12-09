package ctxgen

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// snapshot returns every regular file under dir, keyed by its slash-separated
// relative path, and the set of directories.
func snapshot(t *testing.T, dir string) (map[string][]byte, map[string]bool) {
	t.Helper()
	files := map[string][]byte{}
	dirs := map[string]bool{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			dirs[rel] = true
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[rel] = b
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files, dirs
}

func TestGenerateDeterministic(t *testing.T) {
	a, b, c := t.TempDir(), t.TempDir(), t.TempDir()
	for _, d := range []string{a, b} {
		if err := Generate(d, 500, 7); err != nil {
			t.Fatal(err)
		}
	}
	if err := Generate(c, 500, 8); err != nil {
		t.Fatal(err)
	}

	fa, da := snapshot(t, a)
	fb, db := snapshot(t, b)
	if len(fa) != 500 {
		t.Fatalf("generated %d files, want 500", len(fa))
	}
	if len(fa) != len(fb) || len(da) != len(db) {
		t.Fatalf("same seed: %d files/%d dirs vs %d files/%d dirs", len(fa), len(da), len(fb), len(db))
	}
	for p, content := range fa {
		if !bytes.Equal(content, fb[p]) {
			t.Fatalf("same seed: %s differs", p)
		}
	}
	for p := range da {
		if !db[p] {
			t.Fatalf("same seed: directory %s missing", p)
		}
	}

	// Roughly 2.7 files per directory.
	if perDir := float64(len(fa)) / float64(len(da)); perDir < 2 || perDir > 3.5 {
		t.Errorf("files per directory = %.2f, want about 2.7", perDir)
	}

	fc, _ := snapshot(t, c)
	same := true
	for p, content := range fa {
		if !bytes.Equal(content, fc[p]) {
			same = false
			break
		}
	}
	if same {
		t.Error("different seeds produced identical trees")
	}
}

func TestGenerateIncludesLargeFiles(t *testing.T) {
	dir := t.TempDir()
	if err := Generate(dir, 2000, 1); err != nil {
		t.Fatal(err)
	}
	files, _ := snapshot(t, dir)
	large := 0
	for _, b := range files {
		if len(b) >= 1<<20 {
			large++
		}
	}
	if large == 0 {
		t.Error("no file of at least 1 MiB")
	}
	if large > 5 {
		t.Errorf("%d files of at least 1 MiB, want a few", large)
	}
}
