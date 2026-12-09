package analyze

import (
	"maps"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/fingerprint"
)

// Values of InstructionDiff.Change (the CB100 evidence "change").
const (
	ChangeText     = "text"
	ChangeValue    = "value"
	ChangeInserted = "inserted"
	ChangeRemoved  = "removed"
)

// StepDiff is what differs between a current step and its baseline
// counterpart. The rules that explain a miss root read it.
type StepDiff struct {
	// Step is the current step number.
	Step int
	// Instruction is the first instruction change in the step's stage, up
	// to and including the step.
	Instruction InstructionDiff
	// Selection is the change of what a context COPY or ADD selects,
	// limited to the paths it selects now or selected in the baseline. It
	// is nil for other steps and for a step without a baseline
	// counterpart.
	Selection *fingerprint.ContextDiff
	// Args are the build-arg names given on the command line (or taken from
	// the environment) whose keyed digest changed and which the step or an
	// instruction above it in the stage observes, sorted. They are not
	// modelled in v0.2 (CB900 unmodelled-input).
	Args []string
	// BaseImage reports that the stage's base image digest changed.
	BaseImage bool
	// NamedContext reports that the step or its stage reads a named
	// context, which is not fingerprinted.
	NamedContext bool
	// Comparable is false when the fingerprints use different digest keys
	// or algorithm ids (or there is no baseline); nothing else is set then.
	Comparable bool
}

// InstructionDiff is the first change of the instruction prefix of a step.
type InstructionDiff struct {
	Changed bool
	// Change is ChangeText, ChangeValue, ChangeInserted or ChangeRemoved.
	Change string
	// Keys are the ARG, ENV or LABEL names whose values changed, sorted;
	// only for ChangeValue.
	Keys []string
	// BeforeLine is the current Dockerfile line of the changed
	// instruction: the step itself or an instruction above it. For a
	// removed instruction it is the line of the next remaining one.
	BeforeLine int
	// Before and After are the masked display forms of the changed
	// instruction in the baseline and now; Before is empty for an
	// inserted instruction, After for a removed one.
	Before, After string
}

// DiffSteps compares every step of cur with base and returns the diffs keyed
// by current step number. Stages are aligned by name, else by position;
// steps within a stage by their keyed instruction digests.
func DiffSteps(cur, base *fingerprint.Fingerprint) map[int]StepDiff {
	out := map[int]StepDiff{}
	if cur == nil {
		return out
	}
	ok := comparableRecords(cur, base)
	for _, st := range cur.Stages {
		for _, s := range st.Steps {
			out[s.Step] = StepDiff{Step: s.Step, Comparable: ok}
		}
	}
	if !ok {
		return out
	}
	d := &differ{
		cur: cur, base: base, out: out,
		args:  changedArgs(cur.Build.Args, base.Build.Args),
		named: map[string]bool{},
	}
	for _, nc := range cur.Build.NamedContexts {
		d.named[nc.Name] = true
	}
	for i := range cur.Stages {
		d.stage(&cur.Stages[i], alignStage(cur.Stages, i, base.Stages))
	}
	return out
}

// comparableRecords reports whether two fingerprints share a digest key and
// every algorithm id.
func comparableRecords(cur, base *fingerprint.Fingerprint) bool {
	return base != nil && cur.DigestKey.ID != "" &&
		cur.DigestKey == base.DigestKey && cur.Algorithms == base.Algorithms
}

// changedArgs returns the names of command-line or environment build args
// whose digest differs or that exist on one side only.
func changedArgs(cur, base map[string]fingerprint.Arg) map[string]bool {
	user := func(a fingerprint.Arg) bool {
		return a.Origin == fingerprint.OriginCLI || a.Origin == fingerprint.OriginEnv
	}
	out := map[string]bool{}
	for name := range mapsUnion(cur, base) {
		a, aok := cur[name]
		b, bok := base[name]
		if (user(a) || user(b)) && (!aok || !bok || a.Digest != b.Digest) {
			out[name] = true
		}
	}
	return out
}

func mapsUnion[V any](a, b map[string]V) map[string]struct{} {
	out := make(map[string]struct{}, len(a)+len(b))
	for k := range a {
		out[k] = struct{}{}
	}
	for k := range b {
		out[k] = struct{}{}
	}
	return out
}

// alignStage returns the baseline stage of cur[i]: the one with the same
// name, else the one at the same position unless that one's name belongs to
// another current stage.
func alignStage(cur []fingerprint.Stage, i int, base []fingerprint.Stage) *fingerprint.Stage {
	cs := cur[i]
	if cs.Name != "" {
		for j := range base {
			if base[j].Name == cs.Name {
				return &base[j]
			}
		}
	}
	for j := range base {
		if base[j].Index != cs.Index {
			continue
		}
		if base[j].Name == "" || !slices.ContainsFunc(cur, func(s fingerprint.Stage) bool { return s.Name == base[j].Name }) {
			return &base[j]
		}
		return nil
	}
	return nil
}

// differ holds the state of one DiffSteps call.
type differ struct {
	cur, base *fingerprint.Fingerprint
	out       map[int]StepDiff
	args      map[string]bool
	named     map[string]bool

	ctxDone             bool
	ctxDiff             fingerprint.ContextDiff
	curTable, baseTable *buildcontext.Table
}

// opKind is one step of a stage alignment.
type opKind int

const (
	opEqual opKind = iota
	opText
	opInserted
	opRemoved
)

type op struct {
	kind opKind
	c, b *fingerprint.Step
}

// stage diffs the steps of cs against bs (nil when the stage is new).
func (d *differ) stage(cs, bs *fingerprint.Stage) {
	var baseSteps []fingerprint.Step
	if bs != nil {
		baseSteps = bs.Steps
	}
	var (
		first    *InstructionDiff
		observed = map[string]bool{}
		prefix   []op // current steps so far, with their counterparts
	)
	observe := func(s *fingerprint.Step) {
		if s != nil {
			for k := range s.Values {
				observed[k] = true
			}
		}
	}
	for _, o := range align(cs.Steps, baseSteps) {
		observe(o.c)
		observe(o.b)
		if first == nil {
			first = d.instructionChange(o)
		}
		if o.c == nil {
			continue
		}
		if first != nil && first.Change == ChangeRemoved && first.BeforeLine == 0 {
			first.BeforeLine = o.c.Location.Line
		}
		prefix = append(prefix, o)
		if first == nil && o.b != nil && !d.argObserved(observed) {
			first = valueChange(prefix, d.args)
		}

		sd := d.out[o.c.Step]
		if first != nil {
			sd.Instruction = *first
			sd.Instruction.Keys = slices.Clone(first.Keys)
		}
		for k := range observed {
			if d.args[k] {
				sd.Args = append(sd.Args, k)
			}
		}
		sort.Strings(sd.Args)
		sd.BaseImage = bs != nil && cs.Base.Digest != "" && bs.Base.Digest != "" && cs.Base.Digest != bs.Base.Digest
		sd.NamedContext = d.named[cs.Base.Written] || d.readsNamedContext(o.c)
		sd.Selection = d.selection(o.c, o.b)
		d.out[o.c.Step] = sd
	}
}

// argObserved reports whether a changed command-line arg is observed: a
// value change seen by a step may then come from it rather than from the
// Dockerfile.
func (d *differ) argObserved(observed map[string]bool) bool {
	for k := range observed {
		if d.args[k] {
			return true
		}
	}
	return false
}

// instructionChange returns the instruction change o makes, or nil.
func (d *differ) instructionChange(o op) *InstructionDiff {
	switch o.kind {
	case opInserted:
		return &InstructionDiff{Changed: true, Change: ChangeInserted, BeforeLine: o.c.Location.Line, After: o.c.Instruction.Display}
	case opRemoved:
		return &InstructionDiff{Changed: true, Change: ChangeRemoved, Before: o.b.Instruction.Display}
	case opText:
		c := &InstructionDiff{Changed: true, Change: ChangeText, BeforeLine: o.c.Location.Line,
			Before: o.b.Instruction.Display, After: o.c.Instruction.Display}
		if c.Before == c.After {
			// The masked forms are equal, so a value differs.
			c.Change = ChangeValue
			c.Keys = changedValues(o.c, o.b, d.args)
			if len(c.Keys) == 0 {
				c.Keys = declaredKeys(o.c)
			}
		}
		return c
	}
	return nil
}

// valueChange returns a value change seen by the last step of prefix whose
// instructions are all equal, located at the ARG, ENV or LABEL above it that
// declares the value, or nil.
func valueChange(prefix []op, args map[string]bool) *InstructionDiff {
	last := prefix[len(prefix)-1]
	keys := changedValues(last.c, last.b, args)
	if len(keys) == 0 {
		return nil
	}
	at := last
	for i := len(prefix) - 1; i >= 0; i-- {
		if slices.ContainsFunc(declaredKeys(prefix[i].c), func(k string) bool { return slices.Contains(keys, k) }) {
			at = prefix[i]
			break
		}
	}
	c := &InstructionDiff{Changed: true, Change: ChangeValue, Keys: keys, BeforeLine: at.c.Location.Line, After: at.c.Instruction.Display}
	if at.b != nil {
		c.Before = at.b.Instruction.Display
	}
	return c
}

// changedValues returns the value names whose digests differ between c and
// b, command-line args excluded, sorted.
func changedValues(c, b *fingerprint.Step, args map[string]bool) []string {
	var keys []string
	for k := range mapsUnion(c.Values, b.Values) {
		x, xok := c.Values[k]
		y, yok := b.Values[k]
		if !args[k] && (xok != yok || x != y) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// declaredKeys returns the names an ARG, ENV or LABEL instruction declares,
// read from its masked display (names are never masked).
func declaredKeys(s *fingerprint.Step) []string {
	kw := strings.ToUpper(s.Keyword)
	if kw != "ARG" && kw != "ENV" && kw != "LABEL" {
		return nil
	}
	fields := strings.Fields(s.Instruction.Display)
	if len(fields) < 2 {
		return nil
	}
	fields = fields[1:]
	if kw == "ENV" && !strings.Contains(fields[0], "=") {
		// Legacy form "ENV KEY value".
		return []string{fields[0]}
	}
	var keys []string
	for _, f := range fields {
		if strings.HasPrefix(f, "--") {
			continue
		}
		name, _, hasValue := strings.Cut(f, "=")
		if !hasValue && kw != "ARG" {
			continue
		}
		if name = strings.Trim(name, `"'`); name != "" {
			keys = append(keys, name)
		}
	}
	sort.Strings(keys)
	return keys
}

// readsNamedContext reports whether a COPY or ADD step reads a named
// context.
func (d *differ) readsNamedContext(s *fingerprint.Step) bool {
	if s.Inputs == nil {
		return false
	}
	for _, src := range s.Inputs.Sources {
		if d.named[src.From] {
			return true
		}
	}
	return false
}

// selection diffs the selection of a context COPY or ADD step c against its
// baseline counterpart b.
func (d *differ) selection(c, b *fingerprint.Step) *fingerprint.ContextDiff {
	if c.Inputs == nil || c.Inputs.Selection == nil || b == nil || b.Inputs == nil || b.Inputs.Selection == nil {
		return nil
	}
	if d.cur.Context == nil || d.base.Context == nil {
		return &fingerprint.ContextDiff{}
	}
	if c.Inputs.Selection.Digest == b.Inputs.Selection.Digest {
		return &fingerprint.ContextDiff{Comparable: d.cur.Context.Hash == d.base.Context.Hash}
	}
	if !d.ctxDone {
		d.ctxDone = true
		d.ctxDiff = d.cur.Context.Diff(*d.base.Context)
		d.curTable, d.baseTable = tableOf(d.cur.Context), tableOf(d.base.Context)
	}
	if !d.ctxDiff.Comparable {
		return &fingerprint.ContextDiff{}
	}
	selected, ok := map[string]bool{}, false
	for _, side := range []struct {
		t   *buildcontext.Table
		sel fingerprint.Selector
	}{{d.curTable, c.Inputs.Selection.Selector}, {d.baseTable, b.Inputs.Selection.Selector}} {
		s, err := side.t.Select(selectorOf(side.sel), nil, func(buildcontext.Entry) [32]byte { return [32]byte{} })
		if err != nil {
			continue
		}
		ok = true
		for _, p := range s.Paths {
			selected[p] = true
		}
	}
	out := &fingerprint.ContextDiff{Comparable: true}
	for _, ch := range d.ctxDiff.Changes {
		// Without a usable selection on either side (a source written
		// with an ARG reference), every change is kept.
		if !ok || selected[ch.Path] {
			out.Changes = append(out.Changes, ch)
		}
	}
	return out
}

// selectorOf converts a recorded selector for buildcontext.Table.Select.
func selectorOf(s fingerprint.Selector) buildcontext.Selector {
	return buildcontext.Selector{
		Sources:  s.Src,
		Wildcard: s.Wildcard,
		Exclude:  append([]string{}, s.Exclude...),
		Parents:  s.Parents,
		Follow:   s.Follow,
	}
}

// tableOf rebuilds the paths, types and link targets of a context table so
// a selector can be evaluated on it. Content is not needed: only the
// selected paths are used.
func tableOf(c *fingerprint.Context) *buildcontext.Table {
	entries := map[string]buildcontext.Entry{"": {Type: buildcontext.TypeDir}}
	addDir := func(p string) {
		for ; p != "." && p != ""; p = path.Dir(p) {
			if _, ok := entries[p]; !ok {
				entries[p] = buildcontext.Entry{Path: p, Type: buildcontext.TypeDir}
			}
		}
	}
	for key, dir := range c.Dirs {
		addDir(strings.TrimSuffix(key, "/"))
		for _, n := range dir.Files {
			e := buildcontext.Entry{Path: key + n.Name, Type: buildcontext.TypeOther, Link: n.Link}
			switch n.Type {
			case fingerprint.NodeFile:
				e.Type = buildcontext.TypeFile
			case fingerprint.NodeSymlink:
				e.Type = buildcontext.TypeSymlink
			}
			entries[e.Path] = e
		}
	}
	t := &buildcontext.Table{Entries: make([]buildcontext.Entry, 0, len(entries))}
	for _, p := range slices.Sorted(maps.Keys(entries)) {
		t.Entries = append(t.Entries, entries[p])
	}
	return t
}

// align aligns the steps of a current stage with the baseline's by a longest
// common subsequence of instruction keys. In each run of differing steps,
// removed and inserted steps are paired in order as text changes; the rest
// stay removed (first) and inserted.
func align(cur, base []fingerprint.Step) []op {
	key := func(s fingerprint.Step) string {
		if s.Instruction.Digest != "" {
			return s.Instruction.Digest
		}
		return "\x00" + s.Keyword + "\x00" + s.Instruction.Display
	}
	n, m := len(cur), len(base)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if key(cur[i]) == key(base[j]) {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}

	var out []op
	var ins, rem []*fingerprint.Step
	flush := func() {
		k := min(len(ins), len(rem))
		for x := range k {
			out = append(out, op{kind: opText, c: ins[x], b: rem[x]})
		}
		for _, b := range rem[k:] {
			out = append(out, op{kind: opRemoved, b: b})
		}
		for _, c := range ins[k:] {
			out = append(out, op{kind: opInserted, c: c})
		}
		ins, rem = nil, nil
	}
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && key(cur[i]) == key(base[j]):
			flush()
			out = append(out, op{kind: opEqual, c: &cur[i], b: &base[j]})
			i, j = i+1, j+1
		case j < m && (i == n || lcs[i][j+1] >= lcs[i+1][j]):
			rem = append(rem, &base[j])
			j++
		default:
			ins = append(ins, &cur[i])
			i++
		}
	}
	flush()
	return out
}
