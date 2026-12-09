package redact

import "path/filepath"

// outsidePrefix replaces the directories of a path outside the build context.
const outsidePrefix = "<outside-context>/"

// DisplayPath turns p into the slash-separated relative path cacheblame
// prints. Relative paths are cleaned; absolute paths become relative to cwd
// when they lie inside it, else their base name. Absolute paths are never
// shown (privacy, ARCHITECTURE §8).
func DisplayPath(cwd, p string) string {
	if !filepath.IsAbs(p) {
		return filepath.ToSlash(filepath.Clean(p))
	}
	if cwd != "" {
		if rel, err := filepath.Rel(cwd, p); err == nil && filepath.IsLocal(rel) {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(filepath.Base(p))
}

// OutsideContext displays p relative to the build context ctxDir. Paths
// inside the context are shown as [DisplayPath] shows them; paths outside it
// become "<outside-context>/<base>". Relative paths are taken relative to
// ctxDir.
func OutsideContext(ctxDir, p string) string {
	rel := filepath.Clean(p)
	if filepath.IsAbs(p) {
		r, err := filepath.Rel(ctxDir, p)
		if err != nil {
			return outsidePrefix + filepath.ToSlash(filepath.Base(p))
		}
		rel = r
	}
	if !filepath.IsLocal(rel) {
		return outsidePrefix + filepath.ToSlash(filepath.Base(p))
	}
	return filepath.ToSlash(rel)
}
