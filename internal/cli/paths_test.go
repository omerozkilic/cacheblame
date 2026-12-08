package cli

import (
	"path/filepath"
	"testing"
)

func TestDisplayPath(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "home", "dev", "repo")
	if v := filepath.VolumeName(t.TempDir()); v != "" {
		root = v + root // absolute on Windows too
	}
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
			if got := displayPath(root, tt.p); got != tt.want {
				t.Fatalf("displayPath(%q, %q) = %q, want %q", root, tt.p, got, tt.want)
			}
		})
	}
}
