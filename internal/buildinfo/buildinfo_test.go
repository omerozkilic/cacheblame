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
