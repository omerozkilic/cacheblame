package store

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sync"
	"testing"
)

func TestKeyCreatedOnceUnderRace(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	const n = 16
	keys := make([][]byte, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { keys[i], errs[i] = LoadOrCreateKey(dir) })
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil {
			t.Fatalf("goroutine %d: %v", i, errs[i])
		}
		if len(keys[i]) != 32 {
			t.Fatalf("goroutine %d: key of %d bytes", i, len(keys[i]))
		}
		if !bytes.Equal(keys[i], keys[0]) {
			t.Fatalf("goroutine %d got a different key", i)
		}
	}
	again, err := LoadOrCreateKey(dir)
	if err != nil || !bytes.Equal(again, keys[0]) {
		t.Fatalf("reload: %v, equal %v", err, bytes.Equal(again, keys[0]))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "key" {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("state dir holds %v, want only key", names)
	}
	if runtime.GOOS != "windows" {
		assertMode(t, filepath.Join(dir, "key"), 0o600)
		assertMode(t, dir, 0o700)
	}
}

func TestLoadOrCreateKeyRejectsCorruptKey(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "key"), []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateKey(dir); err == nil {
		t.Fatal("want error for a key of the wrong size")
	}
}

func TestKeyID(t *testing.T) {
	id := KeyID("/src/app", "/src/app/Dockerfile", "runtime", "linux/amd64", "linux")
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(id) {
		t.Fatalf("KeyID = %q, want 32 hex digits", id)
	}
	if again := KeyID("/src/app", "/src/app/Dockerfile", "runtime", "linux/amd64", "linux"); again != id {
		t.Fatal("KeyID is not stable")
	}
	for _, other := range []string{
		KeyID("/src/app2", "/src/app/Dockerfile", "runtime", "linux/amd64", "linux"),
		KeyID("/src/app", "/src/app/Dockerfile.dev", "runtime", "linux/amd64", "linux"),
		KeyID("/src/app", "/src/app/Dockerfile", "build", "linux/amd64", "linux"),
		KeyID("/src/app", "/src/app/Dockerfile", "runtime", "linux/arm64", "linux"),
		// Field boundaries are separated, so moving text between fields
		// changes the id.
		KeyID("/src/ap", "p/src/app/Dockerfile", "runtime", "linux/amd64", "linux"),
	} {
		if other == id {
			t.Errorf("different inputs gave the same id %s", id)
		}
	}
}

func TestStoreKeyCaseFoldsOnWindows(t *testing.T) {
	a := KeyID(`C:\Src\App`, `C:\Src\App\Dockerfile`, "", "windows/amd64", "windows")
	b := KeyID(`c:\src\app`, `c:\src\app\DOCKERFILE`, "", "windows/amd64", "windows")
	if a != b {
		t.Errorf("Windows paths differing in case gave %s and %s", a, b)
	}
	c := KeyID("/Src/App", "/Src/App/Dockerfile", "", "linux/amd64", "linux")
	d := KeyID("/src/app", "/src/app/Dockerfile", "", "linux/amd64", "linux")
	if c == d {
		t.Error("Linux paths differing in case gave the same id")
	}
	// Target and platform are not paths and keep their case.
	if KeyID(`C:\a`, `C:\a\Dockerfile`, "Build", "", "windows") == KeyID(`C:\a`, `C:\a\Dockerfile`, "build", "", "windows") {
		t.Error("target was case-folded")
	}
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != want {
		t.Errorf("%s: mode %o, want %o", filepath.Base(path), got, want)
	}
}
