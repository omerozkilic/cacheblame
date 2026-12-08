package buildcontext

import (
	"io/fs"
	"reflect"
	"testing"
	"testing/fstest"
)

func findPaths(t *testing.T, fsys fs.FS, ig *Ignore) []Candidate {
	t.Helper()
	got, err := FindCandidates(fsys, ig)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func file() *fstest.MapFile { return &fstest.MapFile{} }

func TestFindCandidates(t *testing.T) {
	fsys := fstest.MapFS{
		".git/HEAD":               file(),
		"node_modules/x/index.js": file(),
		"pkg/sub/coverage/r.html": file(),
		"a/b/c/d/node_modules/x":  file(),
		"dist/app":                file(),
		"debug.log":               file(),
		"src/main.go":             file(),
		"vendor/bundle/ruby/x.rb": file(),
		"logs.log/inner":          file(), // a directory named *.log is not a file candidate
		"app/.DS_Store":           file(),
		"app/node_modules.txt":    file(),
		"target/coverage.html":    file(),
	}
	want := []Candidate{
		{Path: ".git", Class: ClassVCS},
		{Path: "app/.DS_Store", Class: ClassFile},
		{Path: "debug.log", Class: ClassFile},
		{Path: "node_modules", Class: ClassDependency},
		{Path: "pkg/sub/coverage", Class: ClassCache},
		{Path: "vendor/bundle", Class: ClassDependency},
	}
	if got := findPaths(t, fsys, nil); !reflect.DeepEqual(got, want) {
		t.Errorf("FindCandidates = %+v\nwant %+v", got, want)
	}
}

func TestFindCandidatesAllClasses(t *testing.T) {
	fsys := fstest.MapFS{}
	want := map[string]CandidateClass{
		".git": ClassVCS, ".hg": ClassVCS, ".svn": ClassVCS,
		"node_modules": ClassDependency, ".venv": ClassDependency, "venv": ClassDependency,
		"coverage": ClassCache, ".nyc_output": ClassCache, "__pycache__": ClassCache,
		".pytest_cache": ClassCache, ".mypy_cache": ClassCache, ".tox": ClassCache,
		".terraform": ClassCache, ".gradle": ClassCache,
		".idea": ClassEditor, ".vscode": ClassEditor, ".claude": ClassEditor, ".cursor": ClassEditor,
	}
	for dir := range want {
		fsys[dir+"/f"] = file()
	}
	for _, d := range []string{"dist", "build", "target", "bin"} {
		fsys[d+"/f"] = file()
	}
	got := map[string]CandidateClass{}
	for _, c := range findPaths(t, fsys, nil) {
		got[c.Path] = c.Class
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("FindCandidates = %v\nwant %v", got, want)
	}
}

func TestFindCandidatesStopsAtCandidateDirs(t *testing.T) {
	fsys := fstest.MapFS{"node_modules/a/node_modules/b": file()}
	want := []Candidate{{Path: "node_modules", Class: ClassDependency}}
	if got := findPaths(t, fsys, nil); !reflect.DeepEqual(got, want) {
		t.Errorf("FindCandidates = %+v, want %+v", got, want)
	}
}

func TestFindCandidatesHonoursIgnore(t *testing.T) {
	fsys := fstest.MapFS{
		"node_modules/x/index.js": file(),
		".git/HEAD":               file(),
	}
	ig, err := LoadIgnore(".dockerignore", []byte("node_modules\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Candidate{{Path: ".git", Class: ClassVCS}}
	if got := findPaths(t, fsys, ig); !reflect.DeepEqual(got, want) {
		t.Errorf("FindCandidates = %+v, want %+v", got, want)
	}
}

func TestFindCandidatesSkipsExcludedDirs(t *testing.T) {
	fsys := fstest.MapFS{
		"web/node_modules/x": file(),
		"api/node_modules/x": file(),
	}
	ig, err := LoadIgnore(".dockerignore", []byte("web\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Candidate{{Path: "api/node_modules", Class: ClassDependency}}
	if got := findPaths(t, fsys, ig); !reflect.DeepEqual(got, want) {
		t.Errorf("FindCandidates = %+v, want %+v", got, want)
	}
}

func TestFindCandidatesDescendsExcludedDirsWithExclusions(t *testing.T) {
	fsys := fstest.MapFS{
		"web/node_modules/x": file(),
		"web/.git/HEAD":      file(),
	}
	ig, err := LoadIgnore(".dockerignore", []byte("web\n!web/node_modules\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Candidate{{Path: "web/node_modules", Class: ClassDependency}}
	if got := findPaths(t, fsys, ig); !reflect.DeepEqual(got, want) {
		t.Errorf("FindCandidates = %+v, want %+v", got, want)
	}
}

func TestFindCandidatesAllowList(t *testing.T) {
	fsys := fstest.MapFS{
		".git/HEAD":           file(),
		"node_modules/x":      file(),
		"src/main.go":         file(),
		"src/debug.log":       file(),
		"src/.idea/workspace": file(),
	}
	ig, err := LoadIgnore(".dockerignore", []byte("*\n!src\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Candidate{
		{Path: "src/.idea", Class: ClassEditor},
		{Path: "src/debug.log", Class: ClassFile},
	}
	if got := findPaths(t, fsys, ig); !reflect.DeepEqual(got, want) {
		t.Errorf("FindCandidates = %+v, want %+v", got, want)
	}
}

func TestFindCandidatesDoesNotFollowSymlinks(t *testing.T) {
	fsys := fstest.MapFS{
		"node_modules": &fstest.MapFile{Data: []byte("../shared/node_modules"), Mode: fs.ModeSymlink},
		"web/.git":     &fstest.MapFile{Data: []byte("../.git-real"), Mode: fs.ModeSymlink},
		"link.log":     &fstest.MapFile{Data: []byte("debug.log.1"), Mode: fs.ModeSymlink},
		"src/main.go":  file(),
	}
	if got := findPaths(t, fsys, nil); len(got) != 0 {
		t.Errorf("FindCandidates = %+v, want none", got)
	}
}
