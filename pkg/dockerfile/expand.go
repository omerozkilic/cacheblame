package dockerfile

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/moby/buildkit/frontend/dockerfile/instructions"
	"github.com/moby/buildkit/frontend/dockerfile/parser"
	"github.com/moby/buildkit/frontend/dockerfile/shell"
)

// BuildOptions are the options of one build that change which stages are
// built and how ARG and ENV values expand.
//
// Build-arg values stay in memory: String, GoString and Format print the
// names only (CLAUDE.md rule 8, ADR-0019).
type BuildOptions struct {
	Target    string            // --target; "" builds the last stage
	Platform  string            // --platform, e.g. "linux/amd64"; "" when not given
	BuildArgs map[string]string // --build-arg values; never formatted
	// NamedContexts are the names given with --build-context. A stage or a
	// FROM image with such a name is replaced by the context, which changes
	// BuildKit's [i/n] numbering. Only the names are needed.
	NamedContexts []string
}

// String prints the options with build-arg names only, never their values.
func (o BuildOptions) String() string {
	keys := slices.Sorted(maps.Keys(o.BuildArgs))
	return fmt.Sprintf("{Target:%s Platform:%s BuildArgs:%v NamedContexts:%v}", o.Target, o.Platform, keys, o.NamedContexts)
}

// GoString prints the options with build-arg names only.
func (o BuildOptions) GoString() string { return o.String() }

// Format implements fmt.Formatter so that every verb prints build-arg names
// only.
func (o BuildOptions) Format(s fmt.State, _ rune) { _, _ = fmt.Fprint(s, o.String()) }

// Env holds the ARG and ENV values in scope at one point of a stage, in
// memory only. String, GoString and Format print the variable names only.
type Env struct {
	vars   map[string]string
	escape rune
}

// Expand expands word the way BuildKit expands COPY and ADD sources: quotes
// are removed and unset variables expand to "". Base-image ENV values are
// not known and count as unset.
func (e Env) Expand(word string) (string, error) {
	esc := e.escape
	if esc == 0 {
		esc = '\\'
	}
	out, _, err := shell.NewLex(esc).ProcessWord(word, refEnv(e.vars))
	return out, err
}

// Keys returns the names of the variables in scope, sorted.
func (e Env) Keys() []string { return refEnv(e.vars).Keys() }

// String prints the variable names only, never their values.
func (e Env) String() string { return fmt.Sprintf("Env%v", e.Keys()) }

// GoString prints the variable names only.
func (e Env) GoString() string { return e.String() }

// Format implements fmt.Formatter so that every verb prints the variable
// names only.
func (e Env) Format(s fmt.State, _ rune) { _, _ = fmt.Fprint(s, e.String()) }

// StageEnv returns the ARG and ENV values in scope in stage stage just before
// the instruction upTo, or at the end of the stage when upTo is nil or not an
// instruction of the stage. A meta ARG is in scope only after the stage
// declares it again; a stage FROM another stage starts with that stage's
// values. Values of the base image's ENV are not known and are left out.
func (f *File) StageEnv(stage int, upTo *Instruction, opt BuildOptions) Env {
	e := Env{vars: map[string]string{}, escape: f.escape()}
	if stage < 0 || stage >= len(f.Stages) {
		return e
	}
	c := f.newEnvState(opt)
	e.vars = c.start(stage)
	ins := f.Stages[stage].Instructions
	for i := range ins {
		if &ins[i] == upTo {
			break
		}
		c.apply(&ins[i], e.vars)
	}
	return e
}

// envState evaluates ARG and ENV instructions for one set of build options.
type envState struct {
	f      *File
	opt    BuildOptions
	global map[string]string // meta ARGs and platform built-ins
	bases  []BaseRef         // stage bases, resolved with the build args
	ends   map[int]map[string]string
}

func (f *File) newEnvState(opt BuildOptions) *envState {
	c := &envState{f: f, opt: opt, ends: map[int]map[string]string{}}
	c.global = f.globalVars(opt)
	c.bases = make([]BaseRef, len(f.Stages))
	for i := range f.Stages {
		c.bases[i] = f.stageBase(i, c.global)
	}
	return c
}

func (c *envState) lex() *shell.Lex { return shell.NewLex(c.f.escape()) }

// start returns a copy of the variables at the start of stage s.
func (c *envState) start(s int) map[string]string {
	if b := c.bases[s]; b.Kind == BaseStage && b.StageIndex < s {
		return maps.Clone(c.end(b.StageIndex))
	}
	return map[string]string{}
}

// end returns the variables at the end of stage s. The result is shared.
func (c *envState) end(s int) map[string]string {
	if env, ok := c.ends[s]; ok {
		return env
	}
	env := c.start(s)
	ins := c.f.Stages[s].Instructions
	for i := range ins {
		c.apply(&ins[i], env)
	}
	c.ends[s] = env
	return env
}

// apply updates env with an ARG or ENV instruction, as BuildKit's dispatcher
// does: a build arg wins over the default, an ARG without a default takes
// the meta ARG's value, and every ENV value is expanded with the variables
// before the instruction.
func (c *envState) apply(in *Instruction, env map[string]string) {
	switch in.Kind {
	case "ARG":
		for _, a := range in.Args {
			if v, ok := c.opt.BuildArgs[a.Name]; ok {
				env[a.Name] = v
				continue
			}
			if a.HasDefault {
				if v, _, err := c.lex().ProcessWord(a.value, refEnv(env)); err == nil {
					env[a.Name] = v
				}
				continue
			}
			if v, ok := c.global[a.Name]; ok {
				env[a.Name] = v
			}
		}
	case "ENV":
		pairs, err := envPairs(in.Original, c.f.escape())
		if err != nil {
			return
		}
		lex := c.lex()
		before := refEnv(maps.Clone(env))
		for _, p := range pairs {
			k, _, kerr := lex.ProcessWord(p[0], before)
			v, _, verr := lex.ProcessWord(p[1], before)
			if kerr == nil && verr == nil && k != "" {
				env[k] = v
			}
		}
	}
}

// globalVars returns the variables visible to FROM: the platform built-ins
// when the platform is known, then the meta ARGs in order, a build arg
// winning over the default.
func (f *File) globalVars(opt BuildOptions) map[string]string {
	g := platformVars(opt.Platform)
	lex := shell.NewLex(f.escape())
	for _, a := range f.MetaArgs {
		if v, ok := opt.BuildArgs[a.Name]; ok {
			g[a.Name] = v
			continue
		}
		if !a.HasDefault {
			continue
		}
		v, _, err := lex.ProcessWord(a.value, refEnv(g))
		if err != nil {
			delete(g, a.Name)
			continue
		}
		g[a.Name] = v
	}
	return g
}

// platformVars returns the TARGET* built-ins for a single platform such as
// "linux/arm64/v8". Nothing is known when the platform is not given or lists
// several platforms.
func platformVars(platform string) map[string]string {
	vars := map[string]string{}
	if platform == "" || strings.Contains(platform, ",") {
		return vars
	}
	parts := strings.Split(platform, "/")
	if len(parts) < 2 {
		return vars
	}
	vars["TARGETPLATFORM"] = platform
	vars["TARGETOS"] = parts[0]
	vars["TARGETARCH"] = parts[1]
	vars["TARGETVARIANT"] = ""
	if len(parts) > 2 {
		vars["TARGETVARIANT"] = parts[2]
	}
	return vars
}

// envPairs returns the key/value pairs of an ENV instruction as written,
// before expansion. Original is the single-line form, so it parses alone.
func envPairs(original string, escape rune) ([][2]string, error) {
	src := original
	if escape != '\\' {
		src = "# escape=" + string(escape) + "\n" + src
	}
	res, err := parser.Parse(strings.NewReader(src))
	if err != nil {
		return nil, err
	}
	if len(res.AST.Children) != 1 {
		return nil, errors.New("not a single instruction")
	}
	cmd, err := instructions.ParseInstruction(res.AST.Children[0])
	if err != nil {
		return nil, err
	}
	ec, ok := cmd.(*instructions.EnvCommand)
	if !ok {
		return nil, errors.New("not an ENV instruction")
	}
	pairs := make([][2]string, 0, len(ec.Env))
	for _, kv := range ec.Env {
		pairs = append(pairs, [2]string{kv.Key, kv.Value})
	}
	return pairs, nil
}

// vertexText returns the instruction text the way BuildKit puts it into a
// vertex name, with ARG and ENV values substituted, or "" for instructions
// BuildKit does not show as steps. The result may hold build-arg values: it
// never leaves memory.
func (f *File) vertexText(in *Instruction, env map[string]string) string {
	text := strings.TrimSpace(in.Original)
	lex := shell.NewLex(f.escape())
	switch in.Kind {
	case "RUN":
		// convert.go dispatchRun: a RUN that is a single heredoc gets a
		// summary of its body; the shell keeps quotes, escapes and unset
		// variables as written.
		if in.Run != nil && len(in.Run.Heredocs) > 0 {
			if h := parser.MustParseHeredoc(in.Run.Command); h != nil {
				data := in.Run.Heredocs[0]
				if h.Chomp {
					data = parser.ChompHeredocContent(data)
				}
				text += " (" + summarizeHeredoc(data) + ")"
			}
		}
		lex.RawQuotes = true
		lex.RawEscapes = true
		lex.SkipUnsetEnv = true
	case "COPY", "ADD", "WORKDIR":
	default:
		return ""
	}
	if w, _, err := lex.ProcessWord(text, refEnv(env)); err == nil {
		text = w
	}
	kw, rest, found := strings.Cut(text, " ")
	if !found {
		return strings.ToUpper(kw)
	}
	return strings.ToUpper(kw) + " " + rest
}

// summarizeHeredoc mirrors BuildKit's summary of a heredoc body: its first
// line, followed by "..." when there are more.
func summarizeHeredoc(doc string) string {
	doc = strings.TrimSpace(doc)
	first, _, more := strings.Cut(doc, "\n")
	if more {
		return first + "..."
	}
	return first
}
