package redact

import (
	"path/filepath"
	"testing"
)

// testRoot is an absolute path on every OS, including Windows.
func testRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join(string(filepath.Separator), "home", "dev", "repo")
	if v := filepath.VolumeName(t.TempDir()); v != "" {
		root = v + root
	}
	return root
}

func TestDisplayPath(t *testing.T) {
	root := testRoot(t)
	outside := filepath.Join(filepath.Dir(root), "other", "ctx")
	tests := []struct {
		name, p, want string
	}{
		{"dot", ".", "."},
		{"relative", filepath.Join("sub", "Dockerfile"), "sub/Dockerfile"},
		{"relative unclean", filepath.Join("sub", ".", "x", "..", "Dockerfile"), "sub/Dockerfile"},
		{"relative parent", filepath.Join("..", "sibling"), "../sibling"},
		{"absolute cwd", root, "."},
		{"absolute inside", filepath.Join(root, "build", "Dockerfile"), "build/Dockerfile"},
		{"absolute outside", outside, "ctx"},
		{"absolute prefix sibling", root + "2", "repo2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DisplayPath(root, tt.p); got != tt.want {
				t.Fatalf("DisplayPath(%q, %q) = %q, want %q", root, tt.p, got, tt.want)
			}
		})
	}
}

func TestDisplayPathWithoutCwd(t *testing.T) {
	p := filepath.Join(testRoot(t), "build", "Dockerfile")
	if got := DisplayPath("", p); got != "Dockerfile" {
		t.Fatalf("DisplayPath(\"\", %q) = %q, want %q", p, got, "Dockerfile")
	}
}

func TestOutsideContext(t *testing.T) {
	root := testRoot(t)
	tests := []struct {
		name, p, want string
	}{
		{"context root", root, "."},
		{"absolute inside", filepath.Join(root, "app", "go.mod"), "app/go.mod"},
		{"relative inside", filepath.Join("app", ".", "go.mod"), "app/go.mod"},
		{"absolute outside", filepath.Join(filepath.Dir(root), "secrets", "id_rsa"), "<outside-context>/id_rsa"},
		{"absolute prefix sibling", filepath.Join(root+"2", "Dockerfile"), "<outside-context>/Dockerfile"},
		{"relative escaping", filepath.Join("..", "other", "Dockerfile"), "<outside-context>/Dockerfile"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := OutsideContext(root, tt.p); got != tt.want {
				t.Fatalf("OutsideContext(%q, %q) = %q, want %q", root, tt.p, got, tt.want)
			}
		})
	}
}
