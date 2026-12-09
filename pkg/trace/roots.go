package trace

import (
	"regexp"
	"slices"
	"strings"
)

// Root is a miss root (design §2.2, D4): a step whose vertex is not cached
// while everything it reads is, so its own inputs caused the miss.
type Root struct {
	Step   int    // cacheblame step number
	Digest string // the root vertex
}

// MissRoots returns the miss roots of a build, sorted by step.
//
// A root is a step vertex that m maps to a step, that is not a FROM (source)
// vertex, not cached, not canceled ("context canceled" siblings of a failed
// step report unreliable cache flags) and was started, and whose inputs are
// all cached step vertices, source vertices (base images, named and local
// contexts) or internal vertices. Cache import and export vertices are
// internal: they are never step vertices and never block a root. The stream
// order does not matter; a FROM <stage> has no vertex, so a stage built on
// another continues its chain.
func MissRoots(t *BuildTrace, m Mapping) []Root {
	byStep := map[int]string{}
	for _, d := range t.Order {
		v := t.Vertices[d]
		steps := m.Vertices[d]
		if len(steps) == 0 || m.isSource(d, v) || v.Cached || v.Canceled || v.Started == nil && !v.Failed {
			continue
		}
		if slices.ContainsFunc(v.Inputs, func(in string) bool { return m.blocks(t, in) }) {
			continue
		}
		for _, n := range steps {
			if _, ok := byStep[n]; !ok {
				byStep[n] = d
			}
		}
	}
	roots := make([]Root, 0, len(byStep))
	for n, d := range byStep {
		roots = append(roots, Root{Step: n, Digest: d})
	}
	slices.SortFunc(roots, func(a, b Root) int { return a.Step - b.Step })
	return roots
}

// isSource reports whether vertex d is a FROM vertex.
func (m Mapping) isSource(d string, v *Vertex) bool {
	if m.from[d] {
		return true
	}
	text, ok := parseStepVertexName(v.Name())
	return ok && strings.HasPrefix(text, "FROM ")
}

// blocks reports whether input in keeps its consumer from being a root: it
// is a step vertex, mapped or not, that is not cached. Inputs missing from
// the trace are not known to be steps.
func (m Mapping) blocks(t *BuildTrace, in string) bool {
	v, ok := t.Vertices[in]
	if !ok || v.Cached || m.isSource(in, v) {
		return false
	}
	_, step := parseStepVertexName(v.Name())
	return step || len(m.Vertices[in]) > 0
}

// Cache import states.
const (
	ImportPresent = "present" // the import vertex completed
	ImportFailed  = "failed"  // the import vertex reported an error
	ImportMissing = "missing" // buildx skipped the import with a warning; there is no vertex
)

// ImportStatus is the state of one cache import of a build. It holds the
// cache type only, never the source path, reference or id.
type ImportStatus struct {
	Kind string // ImportPresent, ImportFailed or ImportMissing
	Type string // "local", "registry", "gha", "s3", "azblob", …
}

const importPrefix = "importing cache manifest from "

// cacheTypes are the importer types BuildKit names in the vertex
// ("local:<id>", "gha:…"); any other value is a registry reference.
var cacheTypes = []string{"local", "gha", "s3", "azblob"}

// skippedImport matches the warning buildx prints when it skips a cache
// import before the solve, such as a missing local directory or missing
// blobs (BuildKit client/solve.go).
var skippedImport = regexp.MustCompile(`^WARNING: ([a-z0-9]+) cache import at .* skipped`)

// CacheImports classifies the cache imports of a build: one status per
// "importing cache manifest from …" vertex, in stream order, then one per
// skipped-import warning.
func CacheImports(t *BuildTrace) []ImportStatus {
	out := []ImportStatus{}
	for _, d := range t.Order {
		v := t.Vertices[d]
		src, ok := strings.CutPrefix(v.Name(), importPrefix)
		if !ok {
			continue
		}
		s := ImportStatus{Kind: ImportPresent, Type: "registry"}
		if typ, _, found := strings.Cut(src, ":"); found && slices.Contains(cacheTypes, typ) {
			s.Type = typ
		}
		if v.Failed {
			s.Kind = ImportFailed
		}
		out = append(out, s)
	}
	for _, w := range t.Warnings {
		if m := skippedImport.FindStringSubmatch(w); m != nil {
			out = append(out, ImportStatus{Kind: ImportMissing, Type: m[1]})
		}
	}
	return out
}
