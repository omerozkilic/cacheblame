package buildcontext

import (
	"io/fs"
	"path"
	"sort"
	"strings"
)

// CandidateClass groups paths that likely do not belong in a build context.
type CandidateClass string

// Candidate classes (D15).
const (
	ClassVCS        CandidateClass = "vcs"
	ClassDependency CandidateClass = "dependency"
	ClassCache      CandidateClass = "cache"
	ClassEditor     CandidateClass = "editor"
	ClassFile       CandidateClass = "file"
)

// Candidate is a path in the build context that is likely ignorable.
type Candidate struct {
	// Path is relative to the context root, slash-separated, without a
	// trailing slash.
	Path  string
	Class CandidateClass
}

// maxCandidateDepth is the deepest candidate path, in path segments below the
// context root.
const maxCandidateDepth = 3

// candidateDirs maps directory names to their class. Build-output directories
// (dist, build, target, bin) are deliberately absent: they are often copied
// on purpose.
var candidateDirs = map[string]CandidateClass{
	".git": ClassVCS, ".hg": ClassVCS, ".svn": ClassVCS,
	"node_modules": ClassDependency, ".venv": ClassDependency, "venv": ClassDependency,
	"coverage": ClassCache, ".nyc_output": ClassCache, "__pycache__": ClassCache,
	".pytest_cache": ClassCache, ".mypy_cache": ClassCache, ".tox": ClassCache,
	".terraform": ClassCache, ".gradle": ClassCache,
	".idea": ClassEditor, ".vscode": ClassEditor, ".claude": ClassEditor, ".cursor": ClassEditor,
}

func dirClass(p string) (CandidateClass, bool) {
	name := path.Base(p)
	if c, ok := candidateDirs[name]; ok {
		return c, true
	}
	if name == "bundle" && path.Base(path.Dir(p)) == "vendor" {
		return ClassDependency, true
	}
	return "", false
}

func isFileCandidate(name string) bool {
	return name == ".DS_Store" || strings.HasSuffix(name, ".log")
}

// FindCandidates walks the build context ctx up to three path segments deep
// and returns the likely-ignorable paths that ig does not exclude, sorted by
// Path. Directory candidates match only directories and file candidates only
// regular files; symbolic links are never followed or reported. The walk never
// descends into a candidate directory, and skips excluded directories unless
// ig re-includes paths with "!" patterns. ig may be nil.
func FindCandidates(ctx fs.FS, ig *Ignore) ([]Candidate, error) {
	descendExcluded := ig.hasExclusions()
	var out []Candidate
	err := fs.WalkDir(ctx, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		excluded, err := ig.Excluded(p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if class, ok := dirClass(p); ok {
				if !excluded {
					out = append(out, Candidate{Path: p, Class: class})
				}
				return fs.SkipDir
			}
			if (excluded && !descendExcluded) || strings.Count(p, "/")+1 >= maxCandidateDepth {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() && !excluded && isFileCandidate(d.Name()) {
			out = append(out, Candidate{Path: p, Class: ClassFile})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}
