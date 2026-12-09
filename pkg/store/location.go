package store

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Location kinds.
const (
	// KindLocal is a directory on this machine.
	KindLocal = "local"
	// KindNone disables the store: nothing is read or written.
	KindNone = "none"
)

// Location is where records are kept, as chosen by --store or
// CACHEBLAME_STORE.
type Location struct {
	// Kind is KindLocal or KindNone.
	Kind string
	// Path is the directory of a local store, as given (not made absolute).
	Path string
}

// scheme matches a URL scheme. A Windows drive letter ("C:\…") has no "//"
// and is not a scheme.
var scheme = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*)://`)

// driveAfterSlash matches "/C:" at the start of a file URL path.
var driveAfterSlash = regexp.MustCompile(`^/[A-Za-z]:`)

// reserved maps the schemes of future remote stores to the release that
// adds them (ADR-0018).
var reserved = map[string]string{"gha": "v0.3", "oci": "v0.6"}

// ParseLocation parses a store location: a directory path, file://PATH, or
// "none". The gha:// and oci:// schemes are reserved for later releases;
// any other scheme is an error.
func ParseLocation(s string) (Location, error) {
	if s == "" {
		return Location{}, errors.New("store: empty store location")
	}
	if s == KindNone {
		return Location{Kind: KindNone}, nil
	}
	m := scheme.FindStringSubmatch(s)
	if m == nil {
		return Location{Kind: KindLocal, Path: s}, nil
	}
	name := strings.ToLower(m[1])
	if name == "file" {
		p := s[len(m[0]):]
		if driveAfterSlash.MatchString(p) {
			p = p[1:]
		}
		if p == "" {
			return Location{}, errors.New("store: empty path in file:// store location")
		}
		return Location{Kind: KindLocal, Path: p}, nil
	}
	if release, ok := reserved[name]; ok {
		return Location{}, fmt.Errorf("store: %s:// stores are not supported until %s", name, release)
	}
	return Location{}, fmt.Errorf("store: unknown store scheme %q (use a path, file://PATH or none)", name)
}
