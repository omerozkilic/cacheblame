package buildx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseVersion(t *testing.T) {
	tests := []struct {
		fixture string
		want    Version
	}{
		{"v0.39.0.txt", Version{Major: 0, Minor: 39, Patch: 0, Raw: "v0.39.0"}},
		{"desktop.txt", Version{Major: 0, Minor: 39, Patch: 0, Raw: "v0.39.0-desktop.1"}},
		{"v0.12.1.txt", Version{Major: 0, Minor: 12, Patch: 1, Raw: "v0.12.1"}},
		{"distro.txt", Version{Major: 0, Minor: 21, Patch: 3, Raw: "0.21.3"}},
	}
	for _, tt := range tests {
		out, err := os.ReadFile(filepath.Join("testdata", "version", tt.fixture))
		if err != nil {
			t.Fatal(err)
		}
		got, err := ParseVersion(string(out))
		if err != nil {
			t.Fatalf("%s: %v", tt.fixture, err)
		}
		if got != tt.want {
			t.Errorf("%s: ParseVersion = %+v, want %+v", tt.fixture, got, tt.want)
		}
	}

	for _, bad := range []string{"", "github.com/docker/buildx", "docker: 'buildx' is not a docker command.", "github.com/docker/buildx v0.x.0 abc", "github.com/docker/buildx v1.2 abc"} {
		if v, err := ParseVersion(bad); err == nil {
			t.Errorf("ParseVersion(%q) = %+v, want an error", bad, v)
		}
	}
}

func TestVersionAtLeast(t *testing.T) {
	tests := []struct {
		v, minimum Version
		want       bool
	}{
		{Version{0, 39, 0, ""}, MinBuild, true},
		{Version{0, 13, 0, ""}, MinBuild, true},
		{Version{0, 12, 9, ""}, MinBuild, false},
		{Version{0, 20, 2, ""}, MinExplain, false},
		{Version{0, 21, 0, ""}, MinExplain, true},
		{Version{1, 0, 0, ""}, MinExplain, true},
		{Version{0, 13, 1, ""}, Version{0, 13, 2, ""}, false},
		{Version{0, 39, 0, "v0.39.0-desktop.1"}, Version{0, 39, 0, ""}, true},
	}
	for _, tt := range tests {
		if got := tt.v.AtLeast(tt.minimum); got != tt.want {
			t.Errorf("%v.AtLeast(%v) = %v, want %v", tt.v, tt.minimum, got, tt.want)
		}
	}
	if MinBuild != (Version{Major: 0, Minor: 13, Patch: 0}) || MinExplain != (Version{Major: 0, Minor: 21, Patch: 0}) {
		t.Errorf("MinBuild = %v, MinExplain = %v; design D5 says v0.13.0 and v0.21.0", MinBuild, MinExplain)
	}
}

func TestVersionString(t *testing.T) {
	if s := (Version{0, 39, 0, "v0.39.0-desktop.1"}).String(); s != "v0.39.0-desktop.1" {
		t.Errorf("String = %q", s)
	}
	if s := MinExplain.String(); s != "v0.21.0" {
		t.Errorf("String = %q", s)
	}
}
