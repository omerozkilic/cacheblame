package buildx

// FlagKind tells how a buildx flag takes its value.
type FlagKind int

// Flag kinds.
const (
	// FlagBool takes no separate argument; "--flag=false" is allowed.
	FlagBool FlagKind = iota
	// FlagValue always takes a value: "--flag value", "--flag=value",
	// "-f value", "-fvalue" or "-f=value".
	FlagValue
	// FlagOptionalValue takes a value only in the "--flag=value" form (a
	// pflag NoOptDefVal), like --check.
	FlagOptionalValue
)

// String returns the constant's name.
func (k FlagKind) String() string {
	switch k {
	case FlagBool:
		return "FlagBool"
	case FlagValue:
		return "FlagValue"
	case FlagOptionalValue:
		return "FlagOptionalValue"
	}
	return "FlagKind(?)"
}

// Flag is one flag of `docker buildx build`.
type Flag struct {
	Long   string // name without the leading "--"
	Short  string // one-letter shorthand without the "-", or ""
	Kind   FlagKind
	Hidden bool // registered but not shown by --help
}

// BuildFlags are the flags of `docker buildx build` in buildx v0.39.0
// (commands/build.go:556-686, commands/root.go:151-152 and cobra's help flag),
// checked against testdata/build-help-v0.39.0.txt.
var BuildFlags = []Flag{
	{Long: "add-host", Kind: FlagValue},
	{Long: "allow", Kind: FlagValue},
	{Long: "annotation", Kind: FlagValue},
	{Long: "attest", Kind: FlagValue},
	{Long: "build-arg", Kind: FlagValue},
	{Long: "build-context", Kind: FlagValue},
	{Long: "builder", Kind: FlagValue},
	{Long: "cache-from", Kind: FlagValue},
	{Long: "cache-to", Kind: FlagValue},
	{Long: "call", Kind: FlagValue},
	{Long: "cgroup-parent", Kind: FlagValue},
	{Long: "check", Kind: FlagOptionalValue},
	{Long: "debug", Short: "D", Kind: FlagBool},
	{Long: "file", Short: "f", Kind: FlagValue},
	{Long: "iidfile", Kind: FlagValue},
	{Long: "label", Kind: FlagValue},
	{Long: "load", Kind: FlagBool},
	{Long: "metadata-file", Kind: FlagValue},
	{Long: "network", Kind: FlagValue},
	{Long: "no-cache", Kind: FlagBool},
	{Long: "no-cache-filter", Kind: FlagValue},
	{Long: "output", Short: "o", Kind: FlagValue},
	{Long: "platform", Kind: FlagValue},
	{Long: "policy", Kind: FlagValue},
	{Long: "progress", Kind: FlagValue},
	{Long: "provenance", Kind: FlagValue},
	{Long: "pull", Kind: FlagBool},
	{Long: "push", Kind: FlagBool},
	{Long: "quiet", Short: "q", Kind: FlagBool},
	{Long: "resource", Kind: FlagValue},
	{Long: "sbom", Kind: FlagValue},
	{Long: "secret", Kind: FlagValue},
	{Long: "shm-size", Kind: FlagValue},
	{Long: "ssh", Kind: FlagValue},
	{Long: "tag", Short: "t", Kind: FlagValue},
	{Long: "target", Kind: FlagValue},
	{Long: "ulimit", Kind: FlagValue},

	// Hidden flags.
	{Long: "compress", Kind: FlagBool, Hidden: true},
	{Long: "cpu-period", Kind: FlagValue, Hidden: true},
	{Long: "cpu-quota", Kind: FlagValue, Hidden: true},
	{Long: "cpu-shares", Short: "c", Kind: FlagValue, Hidden: true},
	{Long: "cpuset-cpus", Kind: FlagValue, Hidden: true},
	{Long: "cpuset-mems", Kind: FlagValue, Hidden: true},
	{Long: "force-rm", Kind: FlagBool, Hidden: true},
	{Long: "help", Short: "h", Kind: FlagBool, Hidden: true},
	{Long: "isolation", Kind: FlagValue, Hidden: true},
	{Long: "memory", Short: "m", Kind: FlagValue, Hidden: true},
	{Long: "memory-swap", Kind: FlagValue, Hidden: true},
	{Long: "print", Kind: FlagValue, Hidden: true},
	{Long: "rm", Kind: FlagBool, Hidden: true},
	{Long: "security-opt", Kind: FlagValue, Hidden: true},
	{Long: "squash", Kind: FlagBool, Hidden: true},
}

func lookupLong(name string) (Flag, bool) {
	for _, f := range BuildFlags {
		if f.Long == name {
			return f, true
		}
	}
	return Flag{}, false
}

func lookupShort(c byte) (Flag, bool) {
	for _, f := range BuildFlags {
		if len(f.Short) == 1 && f.Short[0] == c {
			return f, true
		}
	}
	return Flag{}, false
}
