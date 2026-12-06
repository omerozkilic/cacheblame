// Package buildinfo reports the version and build metadata of the cacheblame binary.
package buildinfo

import (
	"runtime"
	"runtime/debug"
)

// Set at release time with -ldflags "-X github.com/omerozkilic/cacheblame/internal/buildinfo.version=...".
var (
	version string
	commit  string
	date    string
)

// Info describes the running binary.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	Date      string `json:"date"`
	GoVersion string `json:"goVersion"`
	Platform  string `json:"platform"`
}

// Get returns build metadata. Values injected at link time take precedence;
// otherwise the module version recorded by the Go toolchain is used, so that
// binaries built with `go install ...@version` still report their version.
func Get() Info {
	if version != "" {
		return withRuntime(Info{Version: version, Commit: commit, Date: date})
	}
	bi, ok := debug.ReadBuildInfo()
	return fromBuildInfo(bi, ok)
}

func fromBuildInfo(bi *debug.BuildInfo, ok bool) Info {
	info := Info{Version: "dev"}
	if ok && bi != nil && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		info.Version = bi.Main.Version
	}
	return withRuntime(info)
}

func withRuntime(info Info) Info {
	info.GoVersion = runtime.Version()
	info.Platform = runtime.GOOS + "/" + runtime.GOARCH
	return info
}
