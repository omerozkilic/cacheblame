package buildx

import (
	"encoding/csv"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Context kinds of an Invocation.
const (
	ContextLocal = "local"
	ContextStdin = "stdin"
	ContextURL   = "url"
	ContextGit   = "git"
)

// sourceDateEpoch is passed to the build by buildx when it is set in the
// environment and not given as a build arg (commands/build.go:150-154).
const sourceDateEpoch = "SOURCE_DATE_EPOCH"

// Invocation is a parsed `docker buildx build` command line.
//
// Its String, GoString and Format methods never print build-arg values, the
// raw arguments or cache specs (which may hold credentials).
type Invocation struct {
	Args          []string // the user's buildx arguments, verbatim
	Context       string   // positional; "" when absent
	ContextKind   string   // ContextLocal, ContextStdin, ContextURL, ContextGit; "" when absent
	File          string   // -f; "-" (stdin) is not supported by callers
	Target        string
	Platforms     []string // --platform values split at commas, else DOCKER_DEFAULT_PLATFORM
	BuildArgNames []string // sorted; values via BuildArgValues only
	NamedContexts []string // --build-context names, in order
	CacheFrom     []string // raw specs; callers use redact.ParseCacheRef
	CacheTo       []string // raw specs; callers use redact.ParseCacheRef
	Builder       string   // --builder, else BUILDX_BUILDER
	NoCache       bool
	NoCacheFilter []string
	Progress      string // the user's --progress value; "" means auto
	Quiet         bool   // -q
	MetadataFile  string // the user's --metadata-file
	StdoutUsed    bool   // buildx writes to stdout (D26): -q, -o -, dest=-, tar/oci without dest
	Rejected      string // "--call", "--check" or "--print" when present

	buildArgs map[string]string // never formatted
	passArgs  []string          // Args without --progress, -q and --metadata-file
}

// ParseArgs parses the arguments that follow `docker buildx build` with
// buildx v0.39.0's flag table. getenv supplies DOCKER_DEFAULT_PLATFORM,
// BUILDX_BUILDER, SOURCE_DATE_EPOCH and the values of "--build-arg KEY";
// an empty value counts as unset.
//
// Unknown flags are kept. If one could take the next argument as its value,
// the build context cannot be found and ParseArgs asks for "--flag=value".
// Errors never contain argument values.
func ParseArgs(args []string, getenv func(string) string) (*Invocation, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	p := &parser{
		args: args,
		inv:  &Invocation{Args: slices.Clone(args)},
	}
	if err := p.parse(); err != nil {
		return nil, err
	}
	return p.finish(getenv)
}

type parser struct {
	args        []string
	inv         *Invocation
	positionals []string
	buildArgs   []string
	outputs     []string
	pass        []string
}

func (p *parser) parse() error {
	args := p.args
	for i := 0; i < len(args); i++ {
		a := args[i]
		hasNext := i+1 < len(args)
		switch {
		case a == "--":
			p.positionals = append(p.positionals, args[i+1:]...)
			p.pass = append(p.pass, args[i:]...)
			return nil

		case strings.HasPrefix(a, "--"):
			name, value, hasValue := strings.Cut(a[2:], "=")
			f, ok := lookupLong(name)
			if !ok {
				if !hasValue && hasNext && !isFlag(args[i+1]) {
					return ambiguous("--" + name)
				}
				p.pass = append(p.pass, a)
				continue
			}
			consumed := []string{a}
			if !hasValue {
				if f.Kind == FlagValue {
					if !hasNext {
						return fmt.Errorf("flag needs an argument: --%s", name)
					}
					i++
					value = args[i]
					consumed = append(consumed, value)
				} else {
					value = "true"
				}
			}
			if err := p.apply(f, value); err != nil {
				return err
			}
			if !replaced(f) {
				p.pass = append(p.pass, consumed...)
			}

		case strings.HasPrefix(a, "-") && a != "-":
			next, err := p.shortCluster(i)
			if err != nil {
				return err
			}
			i = next

		default:
			p.positionals = append(p.positionals, a)
			p.pass = append(p.pass, a)
		}
	}
	return nil
}

// shortCluster parses "-abc", "-fvalue", "-f=value" and "-f value" at
// args[i] and returns the index of the last argument it consumed.
func (p *parser) shortCluster(i int) (int, error) {
	args := p.args
	s := args[i][1:]
	hasNext := i+1 < len(args)
	var kept strings.Builder
	var extra []string
	for j := 0; j < len(s); j++ {
		c := s[j]
		rest := s[j+1:]
		f, ok := lookupShort(c)
		if !ok {
			if strings.HasPrefix(rest, "=") {
				kept.WriteString(s[j:])
				break
			}
			if rest != "" || (hasNext && !isFlag(args[i+1])) {
				return 0, ambiguous("-" + string(c))
			}
			kept.WriteByte(c)
			continue
		}
		if f.Kind == FlagValue {
			var value string
			switch {
			case strings.HasPrefix(rest, "="):
				value = rest[1:]
			case rest != "":
				value = rest
			case hasNext:
				i++
				value = args[i]
				extra = append(extra, value)
			default:
				return 0, fmt.Errorf("flag needs an argument: -%c", c)
			}
			if err := p.apply(f, value); err != nil {
				return 0, err
			}
			kept.WriteString(s[j:])
			break
		}
		value := "true"
		token := s[j : j+1]
		if strings.HasPrefix(rest, "=") {
			value = rest[1:]
			token = s[j:]
			j = len(s)
		}
		if err := p.apply(f, value); err != nil {
			return 0, err
		}
		if !replaced(f) {
			kept.WriteString(token)
		}
	}
	if kept.Len() > 0 {
		p.pass = append(p.pass, "-"+kept.String())
	}
	p.pass = append(p.pass, extra...)
	return i, nil
}

// replaced reports whether Argv drops the flag because cacheblame sets or
// emulates it.
func replaced(f Flag) bool {
	switch f.Long {
	case "progress", "metadata-file", "quiet":
		return true
	}
	return false
}

func isFlag(a string) bool { return strings.HasPrefix(a, "-") && a != "-" }

func ambiguous(flag string) error {
	return fmt.Errorf("unknown flag %s may take the next argument as its value, so the build context cannot be found; write it as %s=value", flag, flag)
}

func parseBool(flag, value string) (bool, error) {
	b, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("invalid value for --%s: want true or false", flag)
	}
	return b, nil
}

func (p *parser) apply(f Flag, value string) error {
	inv := p.inv
	if f.Kind != FlagValue {
		b, err := parseBool(f.Long, value)
		if f.Long == "check" {
			// --check=<non-bool> is rejected by buildx itself; treat it as set.
			if (err != nil || b) && inv.Rejected == "" {
				inv.Rejected = "--check"
			}
			return nil
		}
		if err != nil {
			return err
		}
		switch f.Long {
		case "no-cache":
			inv.NoCache = b
		case "quiet":
			inv.Quiet = b
		}
		return nil
	}
	switch f.Long {
	case "call", "print":
		if inv.Rejected == "" {
			inv.Rejected = "--" + f.Long
		}
	case "file":
		inv.File = value
	case "target":
		inv.Target = value
	case "platform":
		for _, pl := range strings.Split(value, ",") {
			if pl = strings.TrimSpace(pl); pl != "" {
				inv.Platforms = append(inv.Platforms, pl)
			}
		}
	case "build-arg":
		p.buildArgs = append(p.buildArgs, value)
	case "build-context":
		name, _, _ := strings.Cut(value, "=")
		inv.NamedContexts = append(inv.NamedContexts, name)
	case "cache-from":
		inv.CacheFrom = append(inv.CacheFrom, value)
	case "cache-to":
		inv.CacheTo = append(inv.CacheTo, value)
	case "builder":
		inv.Builder = value
	case "no-cache-filter":
		inv.NoCacheFilter = append(inv.NoCacheFilter, value)
	case "progress":
		inv.Progress = value
	case "metadata-file":
		inv.MetadataFile = value
	case "output":
		p.outputs = append(p.outputs, value)
	}
	return nil
}

func (p *parser) finish(getenv func(string) string) (*Invocation, error) {
	inv := p.inv
	switch len(p.positionals) {
	case 0:
	case 1:
		inv.Context = p.positionals[0]
		inv.ContextKind = contextKind(inv.Context)
	default:
		return nil, fmt.Errorf("docker buildx build takes one build context, got %d positional arguments", len(p.positionals))
	}

	if inv.Platforms == nil {
		for _, pl := range strings.Split(getenv("DOCKER_DEFAULT_PLATFORM"), ",") {
			if pl = strings.TrimSpace(pl); pl != "" {
				inv.Platforms = append(inv.Platforms, pl)
			}
		}
	}
	if inv.Builder == "" {
		inv.Builder = getenv("BUILDX_BUILDER")
	}

	ba := map[string]string{}
	for _, kv := range p.buildArgs {
		k, v, hasValue := strings.Cut(kv, "=")
		if k == "" {
			return nil, errors.New("invalid --build-arg: empty name")
		}
		if hasValue {
			ba[k] = v
		} else if ev := getenv(k); ev != "" {
			ba[k] = ev
		}
	}
	if _, ok := ba[sourceDateEpoch]; !ok {
		if v := getenv(sourceDateEpoch); v != "" {
			ba[sourceDateEpoch] = v
		}
	}
	inv.buildArgs = ba
	for k := range ba {
		inv.BuildArgNames = append(inv.BuildArgNames, k)
	}
	sort.Strings(inv.BuildArgNames)

	if inv.Quiet {
		inv.StdoutUsed = true
	}
	for _, o := range p.outputs {
		if outputUsesStdout(o) {
			inv.StdoutUsed = true
		}
	}
	inv.passArgs = p.pass
	return inv, nil
}

var (
	schemeRE = regexp.MustCompile(`^[a-zA-Z0-9]+://`)
	scpGitRE = regexp.MustCompile(`^[a-zA-Z0-9-_]+@[a-zA-Z0-9-.]+:`)
)

// contextKind classifies the positional context like buildx v0.39.0
// (util/urlutil and BuildKit's dfgitutil.ParseGitRef).
func contextKind(c string) string {
	switch {
	case c == "-":
		return ContextStdin
	case strings.HasPrefix(c, "./"), strings.HasPrefix(c, "../"):
		return ContextLocal
	case strings.HasPrefix(c, "github.com/"):
		return ContextGit
	}
	if scheme := schemeRE.FindString(c); scheme != "" {
		switch strings.ToLower(strings.TrimSuffix(scheme, "://")) {
		case "http", "https":
			u := c
			if k := strings.IndexAny(u, "?#"); k >= 0 {
				u = u[:k]
			}
			if strings.HasSuffix(u, ".git") {
				return ContextGit
			}
			return ContextURL
		case "git", "ssh":
			return ContextGit
		}
		return ContextLocal
	}
	if scpGitRE.MatchString(c) {
		return ContextGit
	}
	return ContextLocal
}

// outputUsesStdout reports whether an --output spec makes buildx write to
// stdout (util/buildflags/export.go and build/opt.go in buildx v0.39.0).
func outputUsesStdout(spec string) bool {
	r := csv.NewReader(strings.NewReader(spec))
	fields, err := r.Read()
	if err != nil {
		return false
	}
	if len(fields) == 1 && fields[0] == spec && !strings.HasPrefix(spec, "type=") {
		return spec == "-"
	}
	var typ, dest string
	attrs := map[string]string{}
	for _, field := range fields {
		k, v, ok := strings.Cut(field, "=")
		if !ok {
			return false
		}
		switch k = strings.ToLower(strings.TrimSpace(k)); k {
		case "type":
			typ = v
		case "dest":
			dest = v
		default:
			attrs[k] = v
		}
	}
	switch typ {
	case "tar":
		return dest == "" || dest == "-"
	case "oci", "docker":
		if tar, err := strconv.ParseBool(attrs["tar"]); err == nil && !tar {
			return false
		}
		return dest == "-" || (dest == "" && typ == "oci")
	}
	return false
}

// BuildArgValues returns a copy of the build args buildx will send, including
// values read from the environment.
func (inv *Invocation) BuildArgValues() map[string]string {
	out := make(map[string]string, len(inv.buildArgs))
	for k, v := range inv.buildArgs {
		out[k] = v
	}
	return out
}

// Argv returns the docker arguments for cacheblame's run of the build: the
// user's arguments without --progress, -q and --metadata-file, with
// --progress=rawjson and --metadata-file metadataFile in front of them.
func (inv *Invocation) Argv(metadataFile string) []string {
	out := []string{"buildx", "build", "--progress=rawjson", "--metadata-file", metadataFile}
	return append(out, inv.passArgs...)
}

// String describes the invocation without build-arg values, raw arguments or
// cache specs.
func (inv Invocation) String() string {
	return fmt.Sprintf("buildx.Invocation{Context: %q, ContextKind: %q, File: %q, Target: %q, Platforms: %q, BuildArgNames: %q, NamedContexts: %q, Builder: %q, NoCache: %t, NoCacheFilter: %q, Progress: %q, Quiet: %t, StdoutUsed: %t, Rejected: %q}",
		inv.Context, inv.ContextKind, inv.File, inv.Target, inv.Platforms, inv.BuildArgNames, inv.NamedContexts,
		inv.Builder, inv.NoCache, inv.NoCacheFilter, inv.Progress, inv.Quiet, inv.StdoutUsed, inv.Rejected)
}

// GoString is String: build-arg values never appear.
func (inv Invocation) GoString() string { return inv.String() }

// Format implements fmt.Formatter so that every verb, including %+v and %#v,
// prints String.
func (inv Invocation) Format(s fmt.State, _ rune) { _, _ = fmt.Fprint(s, inv.String()) }
