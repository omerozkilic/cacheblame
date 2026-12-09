package fingerprint

import (
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/moby/buildkit/frontend/dockerfile/instructions"
	"github.com/moby/buildkit/frontend/dockerfile/parser"
	"github.com/moby/buildkit/frontend/dockerfile/shell"

	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/redact"
	"github.com/omerozkilic/cacheblame/pkg/report"
	"github.com/omerozkilic/cacheblame/pkg/trace"
)

// toolName is the Tool.Name of every fingerprint cacheblame writes.
const toolName = "cacheblame"

// selectionName separates selection digests from other tree digests.
const selectionName = "selection"

// BuildInput is what Build fingerprints. Build-arg values stay in memory:
// they reach the fingerprint only as keyed digests.
type BuildInput struct {
	File    *dockerfile.File
	Plan    *dockerfile.Plan
	Options dockerfile.BuildOptions // build-arg values in memory only
	// ArgOrigins gives the origin of a build arg in Options.BuildArgs:
	// OriginEnv for --build-arg NAME read from the environment. Names not
	// listed are OriginCLI.
	ArgOrigins map[string]string

	// Table is the scanned context; nil when the context is not
	// fingerprinted (not a local directory). Context COPY and ADD steps
	// then keep their selector without a selection digest.
	Table *buildcontext.Table
	// IgnoreFile is the ignore file's display path, "" when there is none.
	IgnoreFile  string
	IgnoreBytes []byte
	// DockerfileBytes are the Dockerfile's contents; File.Path is its
	// display path.
	DockerfileBytes []byte

	Keyer  *Keyer
	ID     string
	Tool   string // cacheblame's version
	Key    KeyRef
	Source *report.Source
	// Build is copied into the fingerprint; Build fills in its Dockerfile,
	// IgnoreFile, Args and NamedContexts.
	Build BuildMeta
	// BaseDigests maps a stage index to the image digest its FROM resolved
	// to ("sha256:…"), when known (for example from provenance).
	BaseDigests map[int]string

	// Trace holds the per-step statuses of the build; TraceSource is
	// trace.SourceRawJSON or trace.SourceHistory.
	Trace       []trace.StepStatus
	TraceSource string
}

// Build fingerprints one build (design §4.1): the Dockerfile and ignore file
// by keyed digest, the build args by keyed digest and origin, the context
// table, and per stage its base reference and its steps. A step holds the
// keyed digest of its normalized instruction, a masked display form, keyed
// digests of the ARG, ENV and LABEL values it can observe and, for COPY and
// ADD, its sources and the selector and keyed selection digest of what it
// reads from the context.
func Build(in BuildInput) (*Fingerprint, error) {
	switch {
	case in.File == nil:
		return nil, errors.New("fingerprint: build without a Dockerfile")
	case in.Plan == nil:
		return nil, errors.New("fingerprint: build without a step plan")
	case in.Keyer == nil:
		return nil, errors.New("fingerprint: build without a digest key")
	}
	b := newBuilder(in)
	k := in.Keyer

	fp := &Fingerprint{
		Kind:          Kind,
		SchemaVersion: SchemaVersion,
		ID:            in.ID,
		Tool:          Tool{Name: toolName, Version: in.Tool},
		DigestKey:     DigestKey{Alg: DigestAlg, ID: k.ID()},
		Algorithms:    Algorithms{File: AlgFile, Instruction: AlgInstruction, Value: AlgValue},
		Key:           in.Key,
		Source:        in.Source,
		Build:         in.Build,
	}
	fp.Build.Dockerfile = DockerfileRef{
		Path:   relativePath(in.File.Path),
		Digest: k.Digest(KindDockerfile, "", in.DockerfileBytes),
	}
	if in.File.Syntax != nil {
		fp.Build.Dockerfile.Syntax = in.File.Syntax.Value
	}
	fp.Build.IgnoreFile = nil
	if in.IgnoreFile != "" {
		fp.Build.IgnoreFile = &FileRef{Path: relativePath(in.IgnoreFile), Digest: k.Digest(KindIgnore, "", in.IgnoreBytes)}
	}
	fp.Build.Args = b.args()
	fp.Build.NamedContexts = make([]NamedContext, 0, len(in.Options.NamedContexts))
	for _, n := range in.Options.NamedContexts {
		fp.Build.NamedContexts = append(fp.Build.NamedContexts, NamedContext{Name: n})
	}
	if in.Table != nil {
		c := EncodeContext(in.Table, k)
		fp.Context = &c
	}
	fp.Stages = b.stages()
	fp.Trace = buildTrace(in.TraceSource, in.Trace)
	return fp, nil
}

// builder holds the state of one Build call.
type builder struct {
	in     BuildInput
	f      *dockerfile.File
	k      *Keyer
	global map[string]string // variables visible to FROM, values in memory
	// defaults lists the meta ARGs whose value is their default.
	defaults map[string]bool
	ends     map[int]map[string]string // declared kinds at the end of a stage
}

func newBuilder(in BuildInput) *builder {
	b := &builder{in: in, f: in.File, k: in.Keyer, ends: map[int]map[string]string{}}
	b.global, b.defaults = b.metaArgs()
	return b
}

// metaArgs evaluates the ARGs before the first FROM the way BuildKit does:
// the platform built-ins when a single platform is known, then each meta ARG
// in order, a build arg winning over the default.
func (b *builder) metaArgs() (vals map[string]string, defaults map[string]bool) {
	vals, defaults = platformVars(b.in.Options.Platform), map[string]bool{}
	lex := shell.NewLex(b.escape())
	for _, a := range b.f.MetaArgs {
		if v, ok := b.in.Options.BuildArgs[a.Name]; ok {
			vals[a.Name] = v
			delete(defaults, a.Name)
			continue
		}
		if !a.HasDefault {
			continue
		}
		raw, ok := b.argDefault(a)
		if !ok {
			continue
		}
		v, _, err := lex.ProcessWord(raw, mapEnv(vals))
		if err != nil {
			delete(vals, a.Name)
			delete(defaults, a.Name)
			continue
		}
		vals[a.Name], defaults[a.Name] = v, true
	}
	return vals, defaults
}

// argDefault returns the default of meta ARG a as written, read again from
// its instruction.
func (b *builder) argDefault(a dockerfile.Arg) (string, bool) {
	n, err := b.node(a.Location)
	if err != nil {
		return "", false
	}
	cmd, err := instructions.ParseInstruction(n)
	if err != nil {
		return "", false
	}
	ac, ok := cmd.(*instructions.ArgCommand)
	if !ok {
		return "", false
	}
	for _, kv := range ac.Args {
		if kv.Key == a.Name && kv.Value != nil {
			return *kv.Value, true
		}
	}
	return "", false
}

// args returns the keyed digests of the build args sent with the build and
// of the meta ARGs that kept their default.
func (b *builder) args() map[string]Arg {
	out := map[string]Arg{}
	for name, v := range b.in.Options.BuildArgs {
		origin := b.in.ArgOrigins[name]
		if origin == "" {
			origin = OriginCLI
		}
		out[name] = Arg{Digest: b.k.Digest(KindArg, name, []byte(v)), Origin: origin}
	}
	for name := range b.defaults {
		out[name] = Arg{Digest: b.k.Digest(KindArg, name, []byte(b.global[name])), Origin: OriginDefault}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// stages fingerprints the built stages in plan order.
func (b *builder) stages() []Stage {
	var (
		out   []Stage
		kinds map[string]string
	)
	for _, s := range b.in.Plan.Steps {
		if len(out) == 0 || out[len(out)-1].Index != s.StageIndex {
			out = append(out, Stage{Index: s.StageIndex, Name: b.f.Stages[s.StageIndex].Name, Base: b.base(s.StageIndex)})
			kinds = maps.Clone(b.startKinds(s.StageIndex))
		}
		st := &out[len(out)-1]
		st.Steps = append(st.Steps, b.step(s, kinds))
		if s.Instr != nil {
			b.declare(s.Instr, kinds)
		}
	}
	return out
}

// base records a stage's FROM reference. A reference that uses a variable
// keeps only its written form: the expanded text could reveal a value.
func (b *builder) base(i int) Base {
	raw := b.f.Stages[i].Base.Raw
	out := Base{Written: raw, Digest: b.in.BaseDigests[i]}
	if strings.Contains(raw, "$") {
		return out
	}
	out.Resolved = raw
	if out.Digest == "" {
		if _, d, ok := strings.Cut(raw, "@"); ok && strings.HasPrefix(d, "sha256:") {
			out.Digest = d
		}
	}
	return out
}

// step fingerprints one plan step; kinds maps the variables in scope to
// the kind of their declaration.
func (b *builder) step(s dockerfile.Step, kinds map[string]string) Step {
	keyword := "FROM"
	if s.Instr != nil {
		keyword = s.Instr.Kind
	}
	out := Step{
		Step:      s.Number,
		StageStep: s.StageStep,
		Keyword:   keyword,
		Location:  Location{Line: s.Location.StartLine, EndLine: s.Location.EndLine},
	}

	n, err := b.node(s.Location)
	var norm []byte
	original := ""
	if s.Instr != nil {
		original = s.Instr.Original
	}
	if err == nil {
		norm = appendNode(nil, n)
		if original == "" {
			original = n.Original
		}
	} else {
		// Not expected for a parsed Dockerfile: fall back to the
		// instruction with its whitespace collapsed.
		norm = []byte(strings.Join(strings.Fields(b.text(s.Location)), " "))
	}
	out.Instruction = Instruction{
		Digest:  b.k.Digest(KindInstr, "", norm),
		Display: redact.Credentials(redact.Instruction(keyword, strings.TrimSpace(original))),
	}

	if s.Instr == nil {
		out.Values = b.fromValues(s.StageIndex)
		return out
	}
	out.Values = b.values(s, n, kinds)
	out.Inputs = b.inputs(s)
	return out
}

// fromValues digests the meta ARGs a stage's FROM refers to.
func (b *builder) fromValues(stage int) map[string]string {
	vals := map[string]string{}
	for _, name := range referenced(b.f.Stages[stage].Base.Raw) {
		if v, ok := b.global[name]; ok {
			vals[name] = b.k.Digest(KindArg, name, []byte(v))
		}
	}
	return nilIfEmpty(vals)
}

// expanding lists the instructions, other than ARG, ENV, LABEL and RUN,
// whose arguments BuildKit expands with the variables in scope.
var expanding = []string{"ADD", "COPY", "EXPOSE", "STOPSIGNAL", "USER", "VOLUME", "WORKDIR"}

// values digests the ARG, ENV and LABEL values an instruction can observe:
// every variable in scope for RUN, the values it sets for ARG, ENV and
// LABEL, and the variables it refers to for instructions BuildKit expands.
func (b *builder) values(s dockerfile.Step, n *parser.Node, kinds map[string]string) map[string]string {
	in := s.Instr
	before := b.f.StageEnv(s.StageIndex, in, b.in.Options)
	vals := map[string]string{}
	put := func(env dockerfile.Env, name string) {
		if !slices.Contains(env.Keys(), name) {
			return
		}
		v, err := env.Expand("${" + name + "}")
		if err != nil {
			return
		}
		kind := KindArg
		if kinds[name] == KindEnv {
			kind = KindEnv
		}
		vals[name] = b.k.Digest(kind, name, []byte(v))
	}

	switch in.Kind {
	case "RUN":
		for _, name := range before.Keys() {
			put(before, name)
		}
	case "ARG", "ENV":
		after := b.f.StageEnv(s.StageIndex, b.next(s), b.in.Options)
		local := maps.Clone(kinds)
		b.declare(in, local)
		kinds = local
		for _, name := range b.declared(in, n) {
			put(after, name)
		}
	case "LABEL":
		for _, kv := range labels(n) {
			if v, err := before.Expand(kv.Value); err == nil {
				vals[kv.Key] = b.k.Digest(KindLabel, kv.Key, []byte(v))
			}
		}
	default:
		if slices.Contains(expanding, in.Kind) {
			for _, name := range referenced(in.Original) {
				put(before, name)
			}
		}
	}
	return nilIfEmpty(vals)
}

// inputs lists what a COPY or ADD step reads: its sources by origin and, for
// sources from the context, the selector and the keyed digest of the
// selection.
func (b *builder) inputs(s dockerfile.Step) *Inputs {
	c := s.Instr.Copy
	if c == nil || len(c.Sources) == 0 {
		return nil
	}
	patterns := make([]string, len(c.Sources))
	for i, p := range c.Sources {
		patterns[i] = redact.Credentials(p)
	}
	out := &Inputs{Sources: []Source{{From: b.sourceOrigin(c.From, s.StageIndex), Patterns: patterns}}}
	if c.From != "" {
		return out
	}

	sel := buildcontext.SelectorFor(c)
	selection := &Selection{Selector: Selector{
		Src:      slices.Clone(patterns),
		Wildcard: sel.Wildcard,
		Exclude:  sel.Exclude,
		Parents:  sel.Parents,
		Follow:   sel.Follow,
	}}
	out.Selection = selection
	if b.in.Table == nil {
		return out
	}
	env := b.f.StageEnv(s.StageIndex, s.Instr, b.in.Options)
	r, err := b.in.Table.Select(sel, env.Expand, b.k.FileLeaf)
	if err != nil || r.Unsupported {
		// A missing source (the build fails) or a remote one: what the
		// step reads is not known.
		return out
	}
	selection.Digest = b.k.Digest(KindTree, selectionName, r.Digest[:])
	return out
}

// sourceOrigin names where a COPY or ADD with --from=from in stage reads:
// "context", a named context, "stage:<name>" or "image:<ref as written>".
func (b *builder) sourceOrigin(from string, stage int) string {
	if from == "" {
		return "context"
	}
	for _, n := range b.in.Options.NamedContexts {
		if strings.EqualFold(n, from) {
			return n
		}
	}
	ref := b.f.ResolveRef(from, stage)
	if ref.Kind == dockerfile.BaseStage {
		return "stage:" + stageName(b.f, ref.StageIndex)
	}
	return "image:" + from
}

// stageName is the stage's name, or "stage-<index>" when it has none.
func stageName(f *dockerfile.File, i int) string {
	if n := f.Stages[i].Name; n != "" {
		return n
	}
	return fmt.Sprintf("stage-%d", i)
}

// next returns the instruction after s in its stage, or nil when s is the
// last one.
func (b *builder) next(s dockerfile.Step) *dockerfile.Instruction {
	ins := b.f.Stages[s.StageIndex].Instructions
	if j := s.StageStep - 1; j < len(ins) {
		return &ins[j]
	}
	return nil
}

// startKinds returns the declaration kinds in scope at the start of stage
// i: a stage built FROM another stage starts with that stage's variables.
func (b *builder) startKinds(i int) map[string]string {
	if base := b.f.Stages[i].Base; base.Kind == dockerfile.BaseStage && base.StageIndex < i {
		return b.endKinds(base.StageIndex)
	}
	return map[string]string{}
}

// endKinds returns the declaration kinds at the end of stage i. The result
// is shared.
func (b *builder) endKinds(i int) map[string]string {
	if k, ok := b.ends[i]; ok {
		return k
	}
	kinds := maps.Clone(b.startKinds(i))
	for j := range b.f.Stages[i].Instructions {
		b.declare(&b.f.Stages[i].Instructions[j], kinds)
	}
	b.ends[i] = kinds
	return kinds
}

// declare records the variables an ARG or ENV instruction declares.
func (b *builder) declare(in *dockerfile.Instruction, kinds map[string]string) {
	kind := KindArg
	switch in.Kind {
	case "ARG":
	case "ENV":
		kind = KindEnv
	default:
		return
	}
	n, err := b.node(in.Location)
	if err != nil && in.Kind == "ENV" {
		return
	}
	for _, name := range b.declared(in, n) {
		kinds[name] = kind
	}
}

// declared returns the names an ARG or ENV instruction sets.
func (b *builder) declared(in *dockerfile.Instruction, n *parser.Node) []string {
	var names []string
	switch in.Kind {
	case "ARG":
		for _, a := range in.Args {
			names = append(names, a.Name)
		}
	case "ENV":
		if n == nil {
			return nil
		}
		cmd, err := instructions.ParseInstruction(n)
		if err != nil {
			return nil
		}
		if ec, ok := cmd.(*instructions.EnvCommand); ok {
			for _, kv := range ec.Env {
				names = append(names, kv.Key)
			}
		}
	}
	return names
}

// labels returns the key/value pairs of a LABEL instruction as written.
func labels(n *parser.Node) []instructions.KeyValuePair {
	if n == nil {
		return nil
	}
	cmd, err := instructions.ParseInstruction(n)
	if err != nil {
		return nil
	}
	if lc, ok := cmd.(*instructions.LabelCommand); ok {
		return lc.Labels
	}
	return nil
}

// text returns the source lines of r, joined.
func (b *builder) text(r dockerfile.Range) string {
	lines := b.f.Lines
	lo, hi := max(r.StartLine, 1), min(r.EndLine, len(lines))
	if lo > hi {
		return ""
	}
	return strings.Join(lines[lo-1:hi], "\n")
}

// node parses the instruction at r again with BuildKit's parser, which
// drops comments, joins continuation lines, splits arguments and keeps
// heredoc bodies.
func (b *builder) node(r dockerfile.Range) (*parser.Node, error) {
	src := b.text(r)
	if esc := b.escape(); esc != '\\' {
		src = "# escape=" + string(esc) + "\n" + src
	}
	res, err := parser.Parse(strings.NewReader(src))
	if err != nil {
		return nil, err
	}
	if len(res.AST.Children) != 1 {
		return nil, errors.New("not a single instruction")
	}
	return res.AST.Children[0], nil
}

func (b *builder) escape() rune {
	if b.f.Escape == 0 {
		return '\\'
	}
	return b.f.Escape
}

// appendNode appends the cb-instr/1 encoding of a parsed instruction: for
// each node of its chain, the value (the keyword upper-cased), flags, JSON
// form, heredocs and nested instructions, every string length-prefixed.
// Whitespace between arguments and comments are not part of it.
func appendNode(b []byte, n *parser.Node) []byte {
	var chain []*parser.Node
	for x := n; x != nil; x = x.Next {
		chain = append(chain, x)
	}
	b = binary.AppendUvarint(b, uint64(len(chain)))
	for i, x := range chain {
		v := x.Value
		if i == 0 {
			v = strings.ToUpper(v)
		}
		b = appendString(b, v)
		b = binary.AppendUvarint(b, uint64(len(x.Flags)))
		for _, f := range x.Flags {
			b = appendString(b, f)
		}
		b = appendBool(b, x.Attributes["json"])
		b = binary.AppendUvarint(b, uint64(len(x.Heredocs)))
		for _, h := range x.Heredocs {
			b = appendString(b, h.Name)
			b = appendString(b, h.Content)
			b = appendBool(b, h.Expand)
			b = appendBool(b, h.Chomp)
		}
		b = binary.AppendUvarint(b, uint64(len(x.Children)))
		for _, c := range x.Children {
			b = appendNode(b, c)
		}
	}
	return b
}

func appendString(b []byte, s string) []byte {
	b = binary.AppendUvarint(b, uint64(len(s)))
	return append(b, s...)
}

func appendBool(b []byte, v bool) []byte {
	if v {
		return append(b, 1)
	}
	return append(b, 0)
}

// varRef matches a variable reference, $NAME or ${NAME…}.
var varRef = regexp.MustCompile(`\$(?:\{([A-Za-z_][A-Za-z0-9_]*)|([A-Za-z_][A-Za-z0-9_]*))`)

// referenced returns the names of the variables s refers to, sorted. An
// escaped reference counts too, which can only add a value.
func referenced(s string) []string {
	var names []string
	for _, m := range varRef.FindAllStringSubmatch(s, -1) {
		name := m[1] + m[2]
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// platformVars returns the TARGET* built-ins for a single platform such as
// "linux/arm64/v8", as BuildKit defines them for FROM.
func platformVars(platform string) map[string]string {
	vars := map[string]string{}
	if platform == "" || strings.Contains(platform, ",") {
		return vars
	}
	parts := strings.Split(platform, "/")
	if len(parts) < 2 {
		return vars
	}
	vars["TARGETPLATFORM"], vars["TARGETOS"], vars["TARGETARCH"], vars["TARGETVARIANT"] = platform, parts[0], parts[1], ""
	if len(parts) > 2 {
		vars["TARGETVARIANT"] = parts[2]
	}
	return vars
}

// mapEnv is a shell.EnvGetter over a map.
type mapEnv map[string]string

func (e mapEnv) Get(k string) (string, bool) {
	v, ok := e[k]
	return v, ok
}

func (e mapEnv) Keys() []string { return slices.Sorted(maps.Keys(e)) }

// relativePath keeps a display path free of host directories: an absolute
// path is reduced to its base name.
func relativePath(p string) string {
	if path.IsAbs(p) || filepath.IsAbs(p) {
		return path.Base(filepath.ToSlash(p))
	}
	return p
}

// buildTrace converts the mapped step statuses, ordered by step. Steps that
// did not run are left out.
func buildTrace(source string, steps []trace.StepStatus) *Trace {
	if source == "" && len(steps) == 0 {
		return nil
	}
	t := &Trace{Source: source}
	for _, s := range steps {
		if s.NotRun {
			continue
		}
		ts := TraceStep{Step: s.Step, Cached: s.Cached, DurationMs: s.DurationMs, Error: s.Failed}
		if s.StartedAt != nil {
			ts.StartedAt = s.StartedAt.UTC().Format(time.RFC3339Nano)
		}
		t.Steps = append(t.Steps, ts)
	}
	slices.SortStableFunc(t.Steps, func(a, b TraceStep) int { return a.Step - b.Step })
	return t
}

func nilIfEmpty(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	return m
}
