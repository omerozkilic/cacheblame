package lint

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

// cb500 reports a COPY or ADD of the whole build context, or of the
// directory holding the dependency manifests, before a dependency install in
// the same stage (design §3, D11).
type cb500 struct{}

func (cb500) Code() string { return "CB500" }

// manifestNames are the dependency manifests of each ecosystem, in the
// order the fix copies them. Entries starting with "*" are suffix globs.
// pip uses the file named by its -r option instead.
var manifestNames = map[string][]string{
	"npm":      {"package.json", "package-lock.json", "npm-shrinkwrap.json"},
	"yarn":     {"package.json", "yarn.lock", ".yarnrc.yml"},
	"pnpm":     {"package.json", "pnpm-lock.yaml", "pnpm-workspace.yaml"},
	"poetry":   {"pyproject.toml", "poetry.lock"},
	"uv":       {"pyproject.toml", "uv.lock"},
	"pipenv":   {"Pipfile", "Pipfile.lock"},
	"go":       {"go.mod", "go.sum"},
	"bundler":  {"Gemfile", "Gemfile.lock"},
	"composer": {"composer.json", "composer.lock"},
	"cargo":    {"Cargo.toml", "Cargo.lock"},
	"maven":    {"pom.xml"},
	"gradle":   {"build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts"},
	"dotnet":   {"*.csproj", "*.sln"},
	"mix":      {"mix.exs", "mix.lock"},
}

const reorderCopyDescription = "Copy only the dependency manifests, install, then copy the rest"

type installPayload struct {
	Ecosystem string `json:"ecosystem"`
	Command   string `json:"command"`
}

type cb500Payload struct {
	Copy      string         `json:"copy"`
	Install   installPayload `json:"install"`
	Manifests []string       `json:"manifests"`
}

func (cb500) Check(in *Input) []report.Finding {
	var out []report.Finding
	for i := range in.Dockerfile.Stages {
		st := &in.Dockerfile.Stages[i]
		for _, src := range contextSources(st) {
			if f, ok := checkSource500(in, st, src); ok {
				out = append(out, f)
			}
		}
	}
	return out
}

// checkSource500 returns the finding for src, if it is a broad source
// followed by an install in its stage.
func checkSource500(in *Input, st *dockerfile.Stage, src Source) (report.Finding, bool) {
	if strings.Contains(src.Path, "$") {
		return report.Finding{}, false
	}
	pos := instrIndex(st, src.Instr)
	var (
		runInstr *dockerfile.Instruction
		inst     install
		segments int
	)
	for j := pos + 1; j < len(st.Instructions) && runInstr == nil; j++ {
		if r := st.Instructions[j].Run; r != nil {
			if found, n, ok := findInstall(r, in.Dockerfile.Escape); ok {
				runInstr, inst, segments = &st.Instructions[j], found, n
			}
		}
	}
	if runInstr == nil {
		return report.Finding{}, false
	}
	names := ecosystemManifests(inst)
	if copiedEarlier(st, pos, names) {
		return report.Finding{}, false
	}
	dir := sourceDir(src.Path)
	manifests := existingManifests(in, src, dir, names)
	if !wholeContext(src.Path) && len(manifests) == 0 {
		return report.Finding{}, false
	}

	df := in.Dockerfile
	f := newFinding("CB500", report.SeverityWarning, instrLocation(df, src.Instr))
	related := instrLocation(df, runInstr)
	related.Role = "invalidated-step"
	f.Related = []report.Location{related}
	f.Summary = fmt.Sprintf("%s on line %d precedes '%s' on line %d; any source change reinstalls dependencies",
		src.Instr.Original, src.Instr.Location.StartLine, inst.Command, runInstr.Location.StartLine)
	ev, err := json.Marshal(cb500Payload{
		Copy:      src.Instr.Original,
		Install:   installPayload(inst),
		Manifests: manifests,
	})
	if err != nil {
		panic(err) // cannot happen: strings and string slices always encode
	}
	f.Evidence = ev

	if segments > 1 || len(manifests) == 0 {
		f.Fix = &report.Fix{Kind: report.FixManual, Description: reorderCopyDescription}
		return f, true
	}
	f.Fix = &report.Fix{
		Kind:        report.FixReorderCopy,
		Description: reorderCopyDescription,
		Edits: []report.Edit{
			{
				File:        df.Path,
				StartLine:   src.Instr.Location.StartLine,
				EndLine:     src.Instr.Location.EndLine,
				Replacement: reorderedLines(df, src, dir, manifests, runInstr),
			},
			{
				File:        df.Path,
				StartLine:   runInstr.Location.StartLine,
				EndLine:     runInstr.Location.EndLine,
				Replacement: []string{},
			},
		},
	}
	return f, true
}

func instrIndex(st *dockerfile.Stage, in *dockerfile.Instruction) int {
	for i := range st.Instructions {
		if &st.Instructions[i] == in {
			return i
		}
	}
	return -1
}

// ecosystemManifests returns the manifest names of inst's ecosystem; for
// pip, the requirements file.
func ecosystemManifests(inst install) []string {
	if inst.Ecosystem == "pip" {
		return []string{requirementsFile(strings.Fields(inst.Command))}
	}
	return manifestNames[inst.Ecosystem]
}

// copiedEarlier reports whether a COPY or ADD before instruction pos of st
// names one of the manifests by base name.
func copiedEarlier(st *dockerfile.Stage, pos int, names []string) bool {
	for i := 0; i < pos; i++ {
		c := st.Instructions[i].Copy
		if c == nil {
			continue
		}
		for _, s := range c.Sources {
			base := path.Base(s)
			for _, n := range names {
				if matchManifest(path.Base(n), base) {
					return true
				}
			}
		}
	}
	return false
}

// matchManifest reports whether base matches the manifest name n, which may
// be a suffix glob such as "*.csproj".
func matchManifest(n, base string) bool {
	if strings.HasPrefix(n, "*") {
		return strings.HasSuffix(base, n[1:]) && len(base) > len(n)-1
	}
	return base == n
}

// sourceDir returns the context directory a source copies, "" for the
// context root.
func sourceDir(src string) string {
	if wholeContext(src) {
		return ""
	}
	d := path.Clean("/" + src)[1:]
	if d == "." {
		return ""
	}
	return d
}

// existingManifests returns the manifests, relative to dir, that are files
// in the readable context, are not excluded by the ignore file and are
// copied by src. It returns an empty, non-nil slice when there are none.
func existingManifests(in *Input, src Source, dir string, names []string) []string {
	found := []string{}
	if !in.ContextReadable || in.Context == nil {
		return found
	}
	for _, n := range names {
		var rels []string
		if strings.HasPrefix(n, "*") {
			rels = globManifests(in.Context, dir, n)
		} else if fs.ValidPath(n) {
			rels = []string{n}
		}
		for _, rel := range rels {
			p := path.Join(dir, rel)
			if !isFile(in.Context, p) {
				continue
			}
			if in.Ignore != nil {
				if ex, err := in.Ignore.Excluded(p); err != nil || ex {
					continue
				}
			}
			if ok, err := includes(src, p); err != nil || !ok {
				continue
			}
			found = append(found, rel)
		}
	}
	return found
}

// globManifests returns the sorted names in dir that match the suffix glob n.
func globManifests(ctx fs.FS, dir, n string) []string {
	d := dir
	if d == "" {
		d = "."
	}
	entries, err := fs.ReadDir(ctx, d)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && matchManifest(n, e.Name()) {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

func isFile(ctx fs.FS, p string) bool {
	st, err := fs.Stat(ctx, p)
	return err == nil && st.Mode().IsRegular()
}

// reorderedLines returns the replacement of the broad source's lines: a COPY
// of the manifests with the same flags and destination, the install RUN,
// then the broad source's own lines.
func reorderedLines(df *dockerfile.File, src Source, dir string, manifests []string, runInstr *dockerfile.Instruction) []string {
	c := src.Instr.Copy
	var flags []string
	if c.Chown != "" {
		flags = append(flags, "--chown="+c.Chown)
	}
	if c.Chmod != "" {
		flags = append(flags, "--chmod="+c.Chmod)
	}
	if c.Link {
		flags = append(flags, "--link")
	}
	dest := c.Dest
	if !strings.HasSuffix(dest, "/") {
		dest += "/"
	}
	// A pip requirements file in a subdirectory keeps its relative path.
	if len(manifests) == 1 {
		if d := path.Dir(manifests[0]); d != "." {
			dest += d + "/"
		}
	}
	words := append([]string{"COPY"}, flags...)
	for _, m := range manifests {
		words = append(words, path.Join(dir, m))
	}
	words = append(words, dest)

	out := []string{strings.Join(words, " ")}
	out = append(out, sourceLines(df, runInstr.Location)...)
	return append(out, sourceLines(df, src.Instr.Location)...)
}

func sourceLines(df *dockerfile.File, rg dockerfile.Range) []string {
	return append([]string(nil), df.Lines[rg.StartLine-1:rg.EndLine]...)
}
