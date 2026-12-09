package analyze

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"sort"
	"strings"
	"testing/fstest"

	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/fingerprint"
	"github.com/omerozkilic/cacheblame/pkg/redact"
	"github.com/omerozkilic/cacheblame/pkg/report"
	"github.com/omerozkilic/cacheblame/pkg/trace"
)

// maxListed is the most paths or changes an evidence list holds; the
// totals count all of them.
const maxListed = 20

// summaryListed is the most paths a summary names.
const summaryListed = 3

// syncHistoryNote marks a CB002 change that causes a miss only when the
// context is sent afresh (design §0.2, D9).
const syncHistoryNote = "depends on sync history"

// CB002 attributes.
const (
	attrMode  = "mode"
	attrXattr = "xattr"
)

// contextRule explains a miss root that is a COPY or ADD from the build
// context by the change of the paths it selects (design §5.1): CB010 for
// changes under a likely-ignorable path, CB001 for content and symlink
// target changes, CB002 for mode and extended-attribute changes and CB003
// for added and removed paths.
type contextRule struct{}

// Explain implements causeRule.
func (contextRule) Explain(c *ruleCtx, root trace.Root, d StepDiff) []report.Cause {
	if d.Selection == nil || !d.Selection.Comparable || c.in.Current == nil || c.in.Current.Context == nil ||
		c.in.Baseline.Baseline == nil || c.in.Baseline.Baseline.Context == nil {
		return nil
	}
	x := &contextExplainer{
		c: c, step: root.Step,
		cur: c.in.Current.Context, base: c.in.Baseline.Baseline.Context,
	}
	return x.explain(d.Selection.Changes)
}

// contextExplainer explains the context changes of one root.
type contextExplainer struct {
	c         *ruleCtx
	step      int
	cur, base *fingerprint.Context
	causes    []report.Cause
}

// modeChange is one CB002 change.
type modeChange struct {
	Path      string `json:"path"`
	Attribute string `json:"attribute"`
	Before    string `json:"before"`
	After     string `json:"after"`
	Note      string `json:"note,omitempty"`

	dir bool
}

func (x *contextExplainer) explain(changes []fingerprint.PathChange) []report.Cause {
	cands := x.candidates(changes)
	byCand := map[string][]fingerprint.PathChange{}
	classes := map[string][]fingerprint.ChangeClass{}
	var paths []string
	for _, ch := range changes {
		if cand, ok := candidateOf(cands, ch.Path); ok {
			byCand[cand.Path] = append(byCand[cand.Path], ch)
			continue
		}
		if _, seen := classes[ch.Path]; !seen {
			paths = append(paths, ch.Path)
		}
		classes[ch.Path] = append(classes[ch.Path], ch.Class)
	}

	var content, added, removed []string
	var modes []modeChange
	for _, p := range paths {
		cl := classes[p]
		if slices.Contains(cl, fingerprint.ChangeAdded) {
			added = append(added, p)
		}
		if slices.Contains(cl, fingerprint.ChangeRemoved) {
			removed = append(removed, p)
		}
		if slices.Contains(cl, fingerprint.ChangeContent) || slices.Contains(cl, fingerprint.ChangeLink) {
			content = append(content, p)
			continue
		}
		for _, class := range cl {
			if m, ok := x.modeChange(p, class); ok {
				modes = append(modes, m)
			}
		}
	}
	if x.cur.ModesUnreliable || x.base.ModesUnreliable {
		modes = append(modes, x.unreliableModes(cands)...)
	}

	x.cb001(content)
	x.cb002(modes)
	x.cb003(collapse(added), collapse(removed))
	for _, cand := range cands {
		if chs := byCand[cand.Path]; len(chs) > 0 {
			x.cb010(cand, chs)
		}
	}
	return x.causes
}

// add appends a cause of code at the root with summary "<instruction> on
// line N [also ]missed because <why>".
func (x *contextExplainer) add(code string, conf report.Confidence, why string, ev any) *report.Cause {
	ref := x.c.stepRef(x.step)
	verb := "missed"
	switch {
	case conf == report.ConfidencePossible && len(x.causes) > 0:
		verb = "may also have missed"
	case conf == report.ConfidencePossible && x.confidence() != report.ConfidencePossible:
		verb = "may have missed"
	case len(x.causes) > 0:
		verb = "also missed"
	}
	cause := newCause(code, x.step, ref.Location)
	cause.Confidence = conf
	cause.Summary = fmt.Sprintf("%s on line %d %s because %s", ref.Instruction, ref.Location.Line, verb, why)
	b, err := json.Marshal(ev)
	if err != nil {
		panic(err) // cannot happen: strings, integers and slices of them always encode
	}
	cause.Evidence = b
	x.causes = append(x.causes, cause)
	return &x.causes[len(x.causes)-1]
}

func (x *contextExplainer) confidence() report.Confidence { return confidence(x.c, x.step) }

func (x *contextExplainer) cb001(paths []string) {
	if len(paths) == 0 {
		return
	}
	x.add("CB001", x.confidence(),
		fmt.Sprintf("the content of %s changed: %s", count(len(paths), "file", "files"), listPaths(paths)),
		struct {
			Paths []string `json:"paths"`
			Total int      `json:"total"`
		}{capList(paths), len(paths)})
}

// cb002 reports mode and xattr changes. Changes that depend on sync
// history (directory modes, xattrs) and modes of a context recorded without
// reliable modes (Windows) are possible; the noted ones are listed last.
func (x *contextExplainer) cb002(modes []modeChange) {
	if len(modes) == 0 {
		return
	}
	slices.SortStableFunc(modes, func(a, b modeChange) int {
		if (a.Note == "") != (b.Note == "") {
			if a.Note == "" {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path+"\x00"+a.Attribute, b.Path+"\x00"+b.Attribute)
	})
	conf := x.confidence()
	if modes[0].Note != "" || x.cur.ModesUnreliable || x.base.ModesUnreliable {
		conf = report.ConfidencePossible
	}
	allModes, allFiles := true, true
	items := make([]string, 0, summaryListed)
	for i, m := range modes {
		allModes = allModes && m.Attribute == attrMode
		allFiles = allFiles && !m.dir
		if i < summaryListed {
			if m.Attribute == attrMode {
				items = append(items, fmt.Sprintf("%s (%s to %s)", m.Path, m.Before, m.After))
			} else {
				items = append(items, m.Path+" (extended attributes)")
			}
		}
	}
	what := "the metadata of"
	if allModes {
		what = "the mode of"
	}
	noun := count(len(modes), "path", "paths")
	if allFiles {
		noun = count(len(modes), "file", "files")
	}
	why := fmt.Sprintf("%s %s changed: %s", what, noun, strings.Join(items, ", "))
	if len(modes) > summaryListed {
		why += fmt.Sprintf(" and %d more", len(modes)-summaryListed)
	}
	if modes[0].Note != "" {
		why += "; such a change " + syncHistoryNote
	}
	listed := modes[:min(len(modes), maxListed)]
	x.add("CB002", conf, why, struct {
		Changes []modeChange `json:"changes"`
		Total   int          `json:"total"`
	}{listed, len(modes)})
}

func (x *contextExplainer) cb003(added, removed []string) {
	if len(added)+len(removed) == 0 {
		return
	}
	var parts []string
	if len(added) > 0 {
		parts = append(parts, fmt.Sprintf("%d added (%s)", len(added), listPaths(added)))
	}
	if len(removed) > 0 {
		parts = append(parts, fmt.Sprintf("%d removed (%s)", len(removed), listPaths(removed)))
	}
	x.add("CB003", x.confidence(), "the set of copied paths changed: "+strings.Join(parts, ", "),
		struct {
			Added        []string `json:"added"`
			Removed      []string `json:"removed"`
			AddedTotal   int      `json:"addedTotal"`
			RemovedTotal int      `json:"removedTotal"`
		}{capList(added), capList(removed), len(added), len(removed)})
}

// cb010 reports the changes under one likely-ignorable path with a fix that
// appends it to the ignore file, or creates .dockerignore when there is
// none.
func (x *contextExplainer) cb010(cand buildcontext.Candidate, chs []fingerprint.PathChange) {
	kinds := map[string]string{}
	var paths []string
	for _, ch := range chs {
		k := "changed"
		switch ch.Class {
		case fingerprint.ChangeAdded:
			k = "added"
		case fingerprint.ChangeRemoved:
			k = "removed"
		}
		if prev, seen := kinds[ch.Path]; !seen {
			paths = append(paths, ch.Path)
			kinds[ch.Path] = k
		} else if prev != k {
			kinds[ch.Path] = "changed"
		}
	}
	paths = collapse(paths)
	tally := map[string]int{}
	for _, p := range paths {
		tally[kinds[p]]++
	}
	var parts []string
	for _, k := range []string{"changed", "added", "removed"} {
		if n := tally[k]; n > 0 {
			parts = append(parts, count(n, "file", "files")+" "+k)
		}
	}

	ig := x.c.in.Ignore
	why := fmt.Sprintf("%s changed (%s); ", cand.Path, strings.Join(parts, ", "))
	fix := &report.Fix{Kind: report.FixDockerignoreAppend, Safe: true, Lines: []string{cand.Path}}
	var related []report.Location
	if ig != nil {
		why += fmt.Sprintf("%s is not excluded by %s", cand.Path, ig.File)
		last := ig.LastLine()
		fix.File = ig.File
		fix.Description = fmt.Sprintf("Add %q to %s", cand.Path, ig.File)
		edit := report.Edit{File: ig.File, Replacement: []string{cand.Path}}
		if last >= 1 {
			edit = report.Edit{File: ig.File, StartLine: last, EndLine: last, Replacement: []string{ig.Lines[last-1], cand.Path}}
		}
		fix.Edits = []report.Edit{edit}
		related = []report.Location{{File: ig.File, Line: max(last, 1), EndLine: max(last, 1), Role: "fix-target"}}
	} else {
		why += "there is no ignore file to exclude it"
		file := path.Join(x.c.in.Inputs.Context, ".dockerignore")
		fix.File = file
		fix.Description = fmt.Sprintf("Create %s excluding %q", file, cand.Path)
		fix.Edits = []report.Edit{{File: file, Create: true, Replacement: []string{cand.Path}}}
	}

	cause := x.add("CB010", x.confidence(), why, struct {
		Path         string   `json:"path"`
		Class        string   `json:"class"`
		ChangedPaths []string `json:"changedPaths"`
		ChangedTotal int      `json:"changedTotal"`
	}{cand.Path, string(cand.Class), capList(paths), len(paths)})
	if cand.Class == buildcontext.ClassVCS || cand.Class == buildcontext.ClassDependency {
		cause.Severity = report.SeverityWarning
	} else {
		cause.Severity = report.SeverityNote
	}
	cause.Related = related
	cause.Fix = fix
}

// modeChange returns the CB002 change of path p for a change class, if the
// class is a metadata change.
func (x *contextExplainer) modeChange(p string, class fingerprint.ChangeClass) (modeChange, bool) {
	switch class {
	case fingerprint.ChangeMode:
		a, aok := lookup(x.cur, p)
		b, bok := lookup(x.base, p)
		if !aok || !bok {
			return modeChange{}, false
		}
		return modeChange{Path: p, Attribute: attrMode, Before: octal(b.mode), After: octal(a.mode)}, true
	case fingerprint.ChangeDirMode:
		a, aok := lookup(x.cur, p)
		b, bok := lookup(x.base, p)
		if !aok || !bok {
			return modeChange{}, false
		}
		return modeChange{Path: p, Attribute: attrMode, Before: octal(b.mode), After: octal(a.mode), Note: syncHistoryNote, dir: true}, true
	case fingerprint.ChangeXattr:
		a, _ := lookup(x.cur, p)
		// Extended-attribute values and digests are never shown.
		return modeChange{Path: p, Attribute: attrXattr, Before: redact.Elided, After: redact.Elided, Note: syncHistoryNote, dir: a.dir}, true
	}
	return modeChange{}, false
}

// unreliableModes compares the modes of the selected paths present in both
// tables when one was recorded without reliable modes: Context.Diff leaves
// them out, and they are reported as possible.
func (x *contextExplainer) unreliableModes(cands []buildcontext.Candidate) []modeChange {
	s := x.c.currentStep(x.step)
	if s == nil || s.Inputs == nil || s.Inputs.Selection == nil {
		return nil
	}
	sel, err := tableOf(x.cur).Select(selectorOf(s.Inputs.Selection.Selector), nil,
		func(buildcontext.Entry) [32]byte { return [32]byte{} })
	if err != nil {
		return nil
	}
	var out []modeChange
	for _, p := range sel.Paths {
		if _, under := candidateOf(cands, p); under {
			continue
		}
		a, aok := lookup(x.cur, p)
		b, bok := lookup(x.base, p)
		if !aok || !bok || a.dir != b.dir || a.symlink || b.symlink || a.mode == b.mode || a.content != b.content {
			continue
		}
		out = append(out, modeChange{Path: p, Attribute: attrMode, Before: octal(b.mode), After: octal(a.mode), dir: a.dir})
	}
	return out
}

// candidates returns the CB010 candidates of the classes vcs, dependency,
// cache and editor that hold a changed path and that the current ignore
// file does not exclude. They are found as lint finds them, on a tree of
// the changed paths.
func (x *contextExplainer) candidates(changes []fingerprint.PathChange) []buildcontext.Candidate {
	tree := fstest.MapFS{}
	for _, ch := range changes {
		info, ok := lookup(x.cur, ch.Path)
		if !ok {
			info, ok = lookup(x.base, ch.Path)
		}
		var mode fs.FileMode
		switch {
		case !ok:
			continue
		case info.dir:
			mode = fs.ModeDir | 0o755
		case info.symlink:
			mode = fs.ModeSymlink
		default:
			mode = 0o644
		}
		tree[ch.Path] = &fstest.MapFile{Mode: mode}
	}
	found, err := buildcontext.FindCandidates(tree, x.c.in.Ignore)
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(found, func(c buildcontext.Candidate) bool { return c.Class == buildcontext.ClassFile })
}

// candidateOf returns the candidate p lies under (or is).
func candidateOf(cands []buildcontext.Candidate, p string) (buildcontext.Candidate, bool) {
	for _, c := range cands {
		if p == c.Path || strings.HasPrefix(p, c.Path+"/") {
			return c, true
		}
	}
	return buildcontext.Candidate{}, false
}

// rowInfo is what the rule reads of one recorded path.
type rowInfo struct {
	dir, symlink bool
	mode         uint16
	content      string
}

// lookup returns the recorded row of path p in c. Implied directories are
// not rows.
func lookup(c *fingerprint.Context, p string) (rowInfo, bool) {
	if d, ok := c.Dirs[p+"/"]; ok && d.Mode != nil {
		return rowInfo{dir: true, mode: *d.Mode}, true
	}
	parent, name := "", p
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		parent, name = p[:i+1], p[i+1:]
	}
	files := c.Dirs[parent].Files
	i := sort.Search(len(files), func(i int) bool { return files[i].Name >= name })
	if i == len(files) || files[i].Name != name {
		return rowInfo{}, false
	}
	n := files[i]
	return rowInfo{symlink: n.Type == fingerprint.NodeSymlink, mode: n.Mode, content: fmt.Sprint(n.Hash, n.Size, n.Link)}, true
}

// collapse drops the directories of a sorted path list that have a listed
// path below them: a new directory is listed by its files, an empty one by
// itself.
func collapse(paths []string) []string {
	out := paths[:0:0]
	for _, p := range paths {
		// Paths below p sort together, from the first one >= p+"/".
		if i := sort.SearchStrings(paths, p+"/"); i < len(paths) && strings.HasPrefix(paths[i], p+"/") {
			continue
		}
		out = append(out, p)
	}
	return out
}

func capList(paths []string) []string {
	out := make([]string, 0, min(len(paths), maxListed))
	return append(out, paths[:min(len(paths), maxListed)]...)
}

// listPaths names the first paths of a list for a summary.
func listPaths(paths []string) string {
	s := strings.Join(paths[:min(len(paths), summaryListed)], ", ")
	if len(paths) > summaryListed {
		s += fmt.Sprintf(" and %d more", len(paths)-summaryListed)
	}
	return s
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func octal(m uint16) string { return fmt.Sprintf("%04o", m) }
