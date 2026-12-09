package buildx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseInspect(t *testing.T) {
	tests := []struct {
		fixture string
		want    BuilderInfo
	}{
		{"docker.txt", BuilderInfo{Name: "default", Driver: "docker", Node: "default", BuildKitVersion: "v0.34.2"}},
		{"docker-container.txt", BuilderInfo{Name: "cb-builder", Driver: "docker-container", Node: "cb-builder0", BuildKitVersion: "v0.35.1"}},
		{"docker-container-stopped.txt", BuilderInfo{Name: "cb-builder", Driver: "docker-container", Node: "cb-builder0"}},
		{"daemon-down.txt", BuilderInfo{Name: "default"}},
	}
	for _, tt := range tests {
		out, err := os.ReadFile(filepath.Join("testdata", "inspect", tt.fixture))
		if err != nil {
			t.Fatal(err)
		}
		got, err := ParseInspect(string(out))
		if err != nil {
			t.Fatalf("%s: %v", tt.fixture, err)
		}
		if got != tt.want {
			t.Errorf("%s: ParseInspect = %+v, want %+v", tt.fixture, got, tt.want)
		}
	}
}

func TestParseInspectRejectsGarbage(t *testing.T) {
	for _, bad := range []string{"", "ERROR: no builder \"x\" found\n", "Driver: docker\n"} {
		if info, err := ParseInspect(bad); err == nil {
			t.Errorf("ParseInspect(%q) = %+v, want an error", bad, info)
		}
	}
}
