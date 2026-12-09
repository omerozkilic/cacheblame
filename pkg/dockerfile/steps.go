package dockerfile

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/moby/buildkit/frontend/dockerfile/shell"
)

// Step is one cacheblame build step: an instruction of a built stage,
// FROM included (ARCHITECTURE §6, design §2.2).
//
// Expanded holds the instruction text with ARG and ENV values substituted,
// for matching vertex names only. It never leaves memory: String, GoString
// and Format print neither it nor any value.
type Step struct {
	// Number is the 1-based index over every instruction of the built stages
	// in Dockerfile order, FROM included; global ARGs before the first FROM
	// are excluded.
	Number int
	// StageIndex is the stage's index in the Dockerfile; StageName is its
	// name, or "stage-<index>" when it has none (as BuildKit names it).
	StageIndex int
	StageName  string
	StageStep  int          // 1-based within the stage; the FROM is 1
	Instr      *Instruction // nil for the FROM step
	Location   Range
	Expanded   expanded
	// BuildKitOrdinal and BuildKitTotal are the [stage i/n] counter BuildKit
	// prints in vertex names. BuildKit counts only a FROM of an image and
	// ADD, COPY, RUN and WORKDIR; BuildKitOrdinal is 0 for every other step.
	// BuildKitTotal is the stage's total for every step.
	BuildKitOrdinal, BuildKitTotal int

	labels    []string     // stage names BuildKit may print for this stage
	fromGroup []stageLabel // for a FROM step: every stage sharing its vertex
}

// stageLabel is how BuildKit prefixes the vertices of one stage.
type stageLabel struct {
	labels []string
	total  int
}

// expanded is instruction text with values substituted. It is never
// formatted.
type expanded struct{ text string }

func (expanded) String() string             { return "[expanded]" }
func (expanded) GoString() string           { return "[expanded]" }
func (expanded) Format(s fmt.State, _ rune) { _, _ = fmt.Fprint(s, "[expanded]") }

// GoString prints the step's position and kind only, never its text.
func (st Step) GoString() string { return st.String() }

// Format implements fmt.Formatter so that every verb, including %+v and %#v,
// prints the step's position and kind only.
func (st Step) Format(s fmt.State, _ rune) { _, _ = fmt.Fprint(s, st.String()) }

// GoString prints the step positions only.
func (p Plan) GoString() string { return p.String() }

// Format implements fmt.Formatter so that every verb prints the step
// positions only.
func (p Plan) Format(s fmt.State, _ rune) { _, _ = fmt.Fprint(s, p.String()) }

func (st Step) isFrom() bool                   { return st.Instr == nil }
func (l stageLabel) accepts(label string) bool { return slices.Contains(l.labels, label) }

// String prints the step's position and kind, never its text.
func (st Step) String() string {
	kind := "FROM"
	if st.Instr != nil {
		kind = st.Instr.Kind
	}
	return fmt.Sprintf("step %d (%s, stage %s step %d, lines %d-%d, buildkit %d/%d)",
		st.Number, kind, st.StageName, st.StageStep, st.Location.StartLine, st.Location.EndLine,
		st.BuildKitOrdinal, st.BuildKitTotal)
}

// Plan is the list of steps of one build.
type Plan struct {
	Steps  []Step
	Stages []int // indexes of the built stages, ascending
	Of     int   // len(Steps)
}

// String prints the step positions only.
func (p Plan) String() string {
	parts := make([]string, 0, len(p.Steps))
	for _, s := range p.Steps {
		parts = append(parts, s.String())
	}
	return fmt.Sprintf("plan of %d steps in stages %v: [%s]", p.Of, p.Stages, strings.Join(parts, "; "))
}

// Plan numbers the steps of the stages built for opt: the target (default:
// the last stage) and the stages it depends on through FROM <stage>,
// COPY --from and RUN --mount=from. A stage replaced by a named context is
// not built.
func (f *File) Plan(opt BuildOptions) (*Plan, error) {
	if len(f.Stages) == 0 {
		return nil, errors.New("no build stage")
	}
	c := f.newEnvState(opt)
	named := map[string]bool{}
	for _, n := range opt.NamedContexts {
		named[normalizeRef(n)] = true
	}

	target := len(f.Stages) - 1
	if opt.Target != "" {
		i := slices.IndexFunc(f.Stages, func(s Stage) bool { return s.Name != "" && strings.EqualFold(s.Name, opt.Target) })
		if i < 0 {
			return nil, fmt.Errorf("target stage %q not found", opt.Target)
		}
		target = i
	}

	replaced := func(i int) bool { return f.Stages[i].Name != "" && named[normalizeRef(f.Stages[i].Name)] }
	built := map[int]bool{}
	var visit func(int)
	visit = func(i int) {
		if i < 0 || i >= len(f.Stages) || built[i] {
			return
		}
		built[i] = true
		if replaced(i) {
			return
		}
		if b := c.bases[i]; b.Kind == BaseStage {
			visit(b.StageIndex)
		}
		for _, in := range f.Stages[i].Instructions {
			for _, ref := range stageRefs(in) {
				visit(f.stageByRef(ref, i))
			}
		}
	}
	visit(target)

	p := &Plan{}
	groups := map[string][]int{} // shared FROM vertex → step indexes
	for i := range f.Stages {
		if !built[i] || replaced(i) {
			continue
		}
		p.Stages = append(p.Stages, i)
		key, steps := f.stageSteps(i, c, named)
		if key != "" {
			groups[key] = append(groups[key], len(p.Steps))
		}
		p.Steps = append(p.Steps, steps...)
	}
	for _, idx := range groups {
		members := make([]stageLabel, 0, len(idx))
		for _, j := range idx {
			members = append(members, stageLabel{labels: p.Steps[j].labels, total: p.Steps[j].BuildKitTotal})
		}
		for _, j := range idx {
			p.Steps[j].fromGroup = members
		}
	}
	for i := range p.Steps {
		p.Steps[i].Number = i + 1
	}
	p.Of = len(p.Steps)
	return p, nil
}

// buildKitCounted reports whether BuildKit numbers an instruction of this
// kind in its [i/n] counter (dockerfile2llb convert.go, cmdTotal).
func buildKitCounted(kind string) bool {
	switch kind {
	case "ADD", "COPY", "RUN", "WORKDIR":
		return true
	}
	return false
}

// stageSteps returns the steps of stage i and, when its FROM is a numbered
// image vertex, the key of that vertex, which stages with the same base
// image and platform share.
func (f *File) stageSteps(i int, c *envState, named map[string]bool) (string, []Step) {
	st := f.Stages[i]
	label := st.Name
	if label == "" {
		label = fmt.Sprintf("stage-%d", i)
	}
	labels := []string{label}
	if len(f.Stages) == 1 {
		// BuildKit drops the stage name when the Dockerfile has one stage,
		// unless a COPY --from or RUN --mount adds an implicit one.
		labels = append(labels, "")
	}

	base := c.bases[i]
	imageFrom := base.Kind == BaseImage || base.Kind == BaseUnresolved
	total := 0
	if imageFrom {
		total = 1
	}
	for _, in := range st.Instructions {
		if buildKitCounted(in.Kind) {
			total++
		}
	}

	ordinal := 0
	key := ""
	from := Step{StageIndex: i, StageName: label, StageStep: 1, Location: st.Location, BuildKitTotal: total, labels: labels}
	if imageFrom && !named[normalizeRef(baseName(base))] {
		// A FROM replaced by a named context has no vertex, but BuildKit
		// still counts it in the total.
		ordinal = 1
		from.BuildKitOrdinal = 1
		key = baseName(base) + "|" + st.Platform
	}
	steps := []Step{from}

	env := c.start(i)
	for j := range st.Instructions {
		in := &st.Instructions[j]
		s := Step{
			StageIndex: i, StageName: label, StageStep: j + 2, Instr: in, Location: in.Location,
			BuildKitTotal: total, labels: labels,
		}
		if buildKitCounted(in.Kind) {
			ordinal++
			s.BuildKitOrdinal = ordinal
			s.Expanded = expanded{f.vertexText(in, env)}
		}
		c.apply(in, env)
		steps = append(steps, s)
	}
	return key, steps
}

// MatchesVertexName reports whether a BuildKit vertex name such as
// "[stage-1 3/5] COPY a.txt ./" is this step: same stage, same [i/n] counter
// and, except for FROM, the same expanded text. BuildKit names a FROM after
// the resolved image, so a FROM step matches on the counter only, and it
// matches the vertex of every stage that shares its base image.
func (st Step) MatchesVertexName(name string) bool {
	label, i, n, text, ok := parseVertexName(name)
	if !ok || st.BuildKitOrdinal == 0 || i != st.BuildKitOrdinal {
		return false
	}
	if st.isFrom() {
		if !strings.HasPrefix(text, "FROM ") {
			return false
		}
		for _, m := range st.fromGroup {
			if m.total == n && m.accepts(label) {
				return true
			}
		}
		return false
	}
	return n == st.BuildKitTotal && slices.Contains(st.labels, label) && text == st.Expanded.text
}

// parseVertexName splits "[platform stage i/n] TEXT". BuildKit pads i to the
// width of n; the platform prefix appears in multi-platform builds.
func parseVertexName(name string) (label string, i, n int, text string, ok bool) {
	if !strings.HasPrefix(name, "[") {
		return "", 0, 0, "", false
	}
	inner, text, found := strings.Cut(name[1:], "] ")
	if !found {
		return "", 0, 0, "", false
	}
	fields := strings.Fields(inner)
	if len(fields) == 0 {
		return "", 0, 0, "", false
	}
	is, ns, found := strings.Cut(fields[len(fields)-1], "/")
	if !found {
		return "", 0, 0, "", false
	}
	i, err1 := strconv.Atoi(is)
	n, err2 := strconv.Atoi(ns)
	if err1 != nil || err2 != nil {
		return "", 0, 0, "", false
	}
	if len(fields) >= 2 && !strings.Contains(fields[len(fields)-2], "/") {
		label = fields[len(fields)-2] // platforms contain '/', stage names cannot
	}
	return label, i, n, text, true
}

// stageBase resolves the FROM of stage i with the build's global variables.
// When the reference cannot be expanded with them, the parsed base (meta ARG
// defaults) is kept.
func (f *File) stageBase(i int, global map[string]string) BaseRef {
	parsed := f.Stages[i].Base
	res, err := shell.NewLex(f.escape()).ProcessWordWithMatches(parsed.Raw, refEnv(global))
	if err != nil || len(res.Unmatched) > 0 || res.Result == "" {
		return parsed
	}
	b := BaseRef{Raw: parsed.Raw, Kind: BaseUnresolved}
	ref := res.Result
	switch {
	case ref == scratchName:
		b.Kind = BaseScratch
	case isIndex(ref):
		if n, _ := strconv.Atoi(ref); n < i {
			b.Kind, b.StageIndex = BaseStage, n
		}
	default:
		if j := slices.IndexFunc(f.Stages[:i], func(s Stage) bool { return s.Name != "" && strings.EqualFold(s.Name, ref) }); j >= 0 {
			b.Kind, b.StageIndex = BaseStage, j
		} else {
			b.Kind, b.resolved = BaseImage, ref
		}
	}
	return b
}

func isIndex(s string) bool {
	_, err := strconv.Atoi(s)
	return err == nil
}

// baseName is the image reference of an image base, as resolved when
// possible.
func baseName(b BaseRef) string {
	if b.resolved != "" {
		return b.resolved
	}
	return b.Raw
}

// mountFrom finds the from= option of RUN --mount flags.
var mountFrom = regexp.MustCompile(`--mount=(?:\S*?,)?from=([^,\s]+)`)

// stageRefs returns the stages or images an instruction reads from:
// COPY --from and RUN --mount=from, as written.
func stageRefs(in Instruction) []string {
	var refs []string
	if in.Copy != nil && in.Copy.From != "" {
		refs = append(refs, in.Copy.From)
	}
	if in.Kind == "RUN" {
		for _, m := range mountFrom.FindAllStringSubmatch(in.Original, -1) {
			refs = append(refs, strings.Trim(m[1], `"'`))
		}
	}
	return refs
}

// stageByRef returns the stage a COPY --from or RUN --mount=from in stage
// current refers to, or -1 for an image.
func (f *File) stageByRef(ref string, current int) int {
	if n, err := strconv.Atoi(ref); err == nil {
		if n >= 0 && n < len(f.Stages) && n != current {
			return n
		}
		return -1
	}
	return slices.IndexFunc(f.Stages, func(s Stage) bool { return s.Name != "" && s.Index != current && strings.EqualFold(s.Name, ref) })
}

// normalizeRef reduces an image reference or a context name to the familiar
// form BuildKit uses to look up named contexts: no docker.io prefix and no
// ":latest" tag.
func normalizeRef(r string) string {
	for _, p := range []string{"docker.io/library/", "index.docker.io/library/", "docker.io/", "index.docker.io/"} {
		if strings.HasPrefix(r, p) {
			r = r[len(p):]
			break
		}
	}
	if !strings.Contains(r, "@") {
		r = strings.TrimSuffix(r, ":latest")
	}
	return strings.ToLower(r)
}
