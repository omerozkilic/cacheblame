package dockerfile

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/moby/buildkit/frontend/dockerfile/shell"
)

// platformPlaceholder stands for the value of a platform built-in ARG. It
// contains none of '/', ':' and '@', so it never adds a path component, a
// tag or a digest to a reference.
const platformPlaceholder = ""

// platformArgs are the platform built-in ARGs that BuildKit always defines.
// Their values depend on the builder, so they expand to platformPlaceholder.
var platformArgs = []string{
	"TARGETPLATFORM", "TARGETOS", "TARGETARCH", "TARGETVARIANT",
	"BUILDPLATFORM", "BUILDOS", "BUILDARCH", "BUILDVARIANT",
}

// scratchName is the reserved name of the empty base image. BuildKit compares
// it case-sensitively.
const scratchName = "scratch"

// Pinned reports whether the resolved reference has a "@sha256:" digest.
func (b BaseRef) Pinned() bool { return strings.Contains(b.resolved, "@sha256:") }

// TagKind classifies the tag of the resolved reference: the text after the
// last ':' that follows the last '/', before any '@'.
func (b BaseRef) TagKind() TagKind {
	ref, _, _ := strings.Cut(b.resolved, "@")
	ref = ref[strings.LastIndex(ref, "/")+1:]
	i := strings.LastIndex(ref, ":")
	switch {
	case i < 0 || i == len(ref)-1:
		return TagNone
	case ref[i+1:] == "latest":
		return TagLatest
	default:
		return TagOther
	}
}

// String returns the reference as written, never the resolved one (D8).
func (b BaseRef) String() string { return b.Raw }

// GoString returns the reference as written, never the resolved one (D8).
func (b BaseRef) GoString() string { return b.Raw }

// Format implements fmt.Formatter so that every verb, including %+v and %#v,
// prints the reference as written only (D8). %q quotes it.
func (b BaseRef) Format(s fmt.State, verb rune) {
	if verb == 'q' {
		_, _ = fmt.Fprintf(s, "%q", b.Raw)
		return
	}
	_, _ = fmt.Fprint(s, b.Raw)
}

// ResolveRef resolves raw, a reference as written in the FROM of stage
// beforeStage or in a COPY --from inside it. Only stages before beforeStage
// can be referenced.
//
// raw is expanded with the defaults of the meta ARGs (ARGs before the first
// FROM); platform built-ins such as TARGETOS match any value. A reference
// that uses another variable without a value is BaseUnresolved.
func (f *File) ResolveRef(raw string, beforeStage int) BaseRef {
	b := BaseRef{Raw: raw, Kind: BaseUnresolved}
	lex := shell.NewLex(f.escape())
	res, err := lex.ProcessWordWithMatches(raw, f.metaEnv(lex))
	if err != nil || len(res.Unmatched) > 0 || res.Result == "" {
		return b
	}
	ref := res.Result
	if ref == scratchName {
		b.Kind = BaseScratch
		return b
	}
	if n, err := strconv.Atoi(ref); err == nil {
		if n >= 0 && n < beforeStage && n < len(f.Stages) {
			b.Kind, b.StageIndex = BaseStage, n
		}
		return b
	}
	if i, ok := f.matchStage(ref, beforeStage); ok {
		b.Kind, b.StageIndex = BaseStage, i
		return b
	}
	b.Kind, b.resolved = BaseImage, ref
	return b
}

// matchStage returns the index of the first stage before beforeStage whose
// name matches ref, case-insensitively. A platform placeholder in ref matches
// any non-empty run of characters other than '/', ':' and '@'.
func (f *File) matchStage(ref string, beforeStage int) (int, bool) {
	parts := strings.Split(ref, platformPlaceholder)
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	re := regexp.MustCompile(`(?i)^` + strings.Join(parts, `[^/:@]+`) + `$`)
	for i := 0; i < beforeStage && i < len(f.Stages); i++ {
		if name := f.Stages[i].Name; name != "" && re.MatchString(name) {
			return i, true
		}
	}
	return 0, false
}

// metaEnv returns the variables visible to FROM: the platform built-ins, then
// the meta ARGs in order, as BuildKit builds them. A default is expanded with
// the variables before it; an ARG without a default keeps any earlier value.
func (f *File) metaEnv(lex *shell.Lex) refEnv {
	env := refEnv{}
	for _, k := range platformArgs {
		env[k] = platformPlaceholder
	}
	for _, a := range f.MetaArgs {
		if !a.HasDefault {
			continue
		}
		res, err := lex.ProcessWordWithMatches(a.value, env)
		if err != nil || len(res.Unmatched) > 0 {
			// The default cannot be known statically.
			delete(env, a.Name)
			continue
		}
		env[a.Name] = res.Result
	}
	return env
}

func (f *File) escape() rune {
	if f.Escape == 0 {
		return '\\'
	}
	return f.Escape
}

// refEnv is a shell.EnvGetter over a map.
type refEnv map[string]string

func (e refEnv) Get(k string) (string, bool) {
	v, ok := e[k]
	return v, ok
}

func (e refEnv) Keys() []string {
	keys := make([]string, 0, len(e))
	for k := range e {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
