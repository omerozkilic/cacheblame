package cli

import "path/filepath"

// displayPath turns p into the slash-separated relative path cacheblame
// prints. Relative paths are cleaned; absolute paths become relative to cwd
// when they lie inside it, else their base name. Absolute paths are never
// shown (privacy, ARCHITECTURE §8).
func displayPath(cwd, p string) string {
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
