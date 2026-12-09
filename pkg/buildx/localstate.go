package buildx

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"time"
)

var refIDRE = regexp.MustCompile(`^[a-z0-9]+$`)

// NewestLocalRef returns the id of the newest ref that buildx recorded in its
// local state for builder and node at or after since, or "" if there is none.
// fsys is rooted at buildx's refs directory ($DOCKER_CONFIG/buildx/refs, which
// holds <builder>/<node>/<ref>, build/localstate.go in buildx v0.39.0). A
// failed build writes no metadata file, so this is how its ref is found.
// Ties on modification time go to the greatest id, so the result is stable.
func NewestLocalRef(fsys fs.FS, builder, node string, since time.Time) (string, error) {
	for _, name := range []string{builder, node} {
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
			return "", fmt.Errorf("invalid builder or node name %q", name)
		}
	}
	entries, err := fs.ReadDir(fsys, path.Join(builder, node))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("reading buildx local state: %w", err)
	}
	var best string
	var bestTime time.Time
	for _, e := range entries {
		if !e.Type().IsRegular() || !refIDRE.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue // removed while listing
		}
		mt := info.ModTime()
		if mt.Before(since) {
			continue
		}
		if best == "" || mt.After(bestTime) || (mt.Equal(bestTime) && e.Name() > best) {
			best, bestTime = e.Name(), mt
		}
	}
	return best, nil
}
