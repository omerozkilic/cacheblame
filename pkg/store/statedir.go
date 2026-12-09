package store

import (
	"errors"
	"path"
	"strings"
)

// StateDir returns the directory of cacheblame's persistent state,
// <state>/cacheblame, for the operating system goos (design §4.3):
//
//   - Linux and BSD: $XDG_STATE_HOME if absolute, otherwise ~/.local/state;
//   - macOS: $XDG_STATE_HOME if absolute, otherwise
//     ~/Library/Application Support (not Caches, which the OS may purge);
//   - Windows: %LocalAppData% (not the roaming %AppData%).
//
// A relative XDG_STATE_HOME is ignored, as the XDG specification requires.
// getenv is os.Getenv and home os.UserHomeDir's result in production; they
// are parameters so that every rule is testable on every OS.
func StateDir(goos string, getenv func(string) string, home string) (string, error) {
	if goos == "windows" {
		base := getenv("LocalAppData")
		if base == "" {
			return "", errors.New("store: %LocalAppData% is not set; use --store to choose a directory")
		}
		return strings.TrimRight(base, `\/`) + `\cacheblame`, nil
	}
	if xdg := getenv("XDG_STATE_HOME"); strings.HasPrefix(xdg, "/") {
		return path.Join(xdg, "cacheblame"), nil
	}
	if home == "" {
		return "", errors.New("store: the home directory is unknown; use --store to choose a directory")
	}
	if goos == "darwin" || goos == "ios" {
		return path.Join(home, "Library", "Application Support", "cacheblame"), nil
	}
	return path.Join(home, ".local", "state", "cacheblame"), nil
}
