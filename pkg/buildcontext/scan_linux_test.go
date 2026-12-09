package buildcontext

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
)

func TestScanXattrFilter(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "plain.txt", "x")
	writeFile(t, root, "tagged.txt", "x")
	writeFile(t, root, "dir/f", "f")
	tagged := filepath.Join(root, "tagged.txt")
	if err := syscall.Setxattr(tagged, "user.cb", []byte("1"), 0); err != nil {
		if errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.EPERM) {
			t.Skipf("user.* xattrs unsupported by the temp filesystem: %v", err)
		}
		t.Fatal(err)
	}
	if err := syscall.Setxattr(filepath.Join(root, "dir"), "user.cb", []byte("d"), 0); err != nil {
		t.Fatal(err)
	}

	tbl, _ := scan(t, root, ScanOptions{GOOS: "linux"})
	if !tbl.XattrsRecorded {
		t.Fatal("XattrsRecorded = false on linux")
	}
	plain, tag, dir := find(t, tbl, "plain.txt"), find(t, tbl, "tagged.txt"), find(t, tbl, "dir")
	if plain.HasXattrs || plain.Xattrs != ([32]byte{}) {
		t.Errorf("plain.txt: HasXattrs %v, Xattrs %x", plain.HasXattrs, plain.Xattrs)
	}
	if !tag.HasXattrs || tag.Xattrs != xattrDigest(map[string][]byte{"user.cb": []byte("1")}) {
		t.Errorf("tagged.txt: HasXattrs %v, Xattrs %x", tag.HasXattrs, tag.Xattrs)
	}
	if !dir.HasXattrs {
		t.Error("dir: directory xattrs not recorded")
	}
	if tag.Content != plain.Content {
		t.Error("xattrs changed the content digest")
	}

	// Changing the value changes the digest.
	if err := syscall.Setxattr(tagged, "user.cb", []byte("2"), 0); err != nil {
		t.Fatal(err)
	}
	changed, _ := scan(t, root, ScanOptions{GOOS: "linux"})
	if find(t, changed, "tagged.txt").Xattrs == tag.Xattrs {
		t.Error("xattr value change kept the digest")
	}

	// Filtered namespaces never contribute (setting them needs privileges).
	before := find(t, changed, "tagged.txt").Xattrs
	added := false
	for _, name := range []string{"trusted.cb", "security.cb"} {
		if err := syscall.Setxattr(tagged, name, []byte("v"), 0); err == nil {
			added = true
		}
	}
	if !added {
		t.Log("trusted.* and security.* not settable here; filter covered by TestKeepXattr")
		return
	}
	filtered, _ := scan(t, root, ScanOptions{GOOS: "linux"})
	if find(t, filtered, "tagged.txt").Xattrs != before {
		t.Error("filtered xattr namespace changed the digest")
	}

	// Not on another OS.
	other, _ := scan(t, root, ScanOptions{GOOS: "darwin"})
	if other.XattrsRecorded || find(t, other, "tagged.txt").HasXattrs {
		t.Error(`GOOS "darwin" recorded xattrs`)
	}
}
