package buildinfo

import (
	"runtime"
	"runtime/debug"
	"testing"
)

func TestGetFallsBackToModuleVersion(t *testing.T) {
	bi := &debug.BuildInfo{Main: debug.Module{Version: "v0.0.1"}}
	got := fromBuildInfo(bi, true)
	if got.Version != "v0.0.1" {
		t.Fatalf("Version = %q, want v0.0.1", got.Version)
	}
}

func TestGetDefaultsToDev(t *testing.T) {
	got := fromBuildInfo(nil, false)
	if got.Version != "dev" {
		t.Fatalf("Version = %q, want dev", got.Version)
	}
}

func TestGetTreatsDevelAsDev(t *testing.T) {
	bi := &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}
	got := fromBuildInfo(bi, true)
	if got.Version != "dev" {
		t.Fatalf("Version = %q, want dev", got.Version)
	}
}

func TestGetPlatform(t *testing.T) {
	want := runtime.GOOS + "/" + runtime.GOARCH
	if got := Get().Platform; got != want {
		t.Fatalf("Platform = %q, want %q", got, want)
	}
}

func TestGetGoVersion(t *testing.T) {
	if got := Get().GoVersion; got != runtime.Version() {
		t.Fatalf("GoVersion = %q, want %q", got, runtime.Version())
	}
}

func TestFromBuildInfoReadsVCSSettings(t *testing.T) {
	bi := &debug.BuildInfo{Settings: []debug.BuildSetting{
		{Key: "vcs.revision", Value: "abcdef1234567890"},
		{Key: "vcs.time", Value: "2026-12-07T10:00:00Z"},
		{Key: "vcs.modified", Value: "false"},
	}}
	got := fromBuildInfo(bi, true)
	if got.Commit != "abcdef1" {
		t.Fatalf("Commit = %q, want abcdef1", got.Commit)
	}
	if got.Date != "2026-12-07T10:00:00Z" {
		t.Fatalf("Date = %q, want 2026-12-07T10:00:00Z", got.Date)
	}
}

func TestFromBuildInfoMarksDirtyTree(t *testing.T) {
	bi := &debug.BuildInfo{Settings: []debug.BuildSetting{
		{Key: "vcs.revision", Value: "abcdef1234567890"},
		{Key: "vcs.modified", Value: "true"},
	}}
	if got := fromBuildInfo(bi, true).Commit; got != "abcdef1-dirty" {
		t.Fatalf("Commit = %q, want abcdef1-dirty", got)
	}
}
