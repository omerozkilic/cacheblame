package buildx

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"testing"
)

// helpFlagRE matches one flag line of `docker buildx build --help`:
// "  -f, --file string   Name of …" or "      --load   Shorthand …".
var helpFlagRE = regexp.MustCompile(`^\s+(?:-([A-Za-z]), )?--([a-z0-9-]+)(?: ([A-Za-z]+))?\s{2,}\S`)

type helpFlag struct {
	short    string
	typeName string // "" for flags without a value type (booleans, --check)
}

func readHelpFlags(t *testing.T, name string) map[string]helpFlag {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	out := map[string]helpFlag{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		m := helpFlagRE.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		out[m[2]] = helpFlag{short: m[1], typeName: m[3]}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if len(out) < 35 {
		t.Fatalf("parsed only %d flags from %s; is the fixture complete?", len(out), name)
	}
	return out
}

// hiddenBuildFlags are the flags buildx v0.39.0 registers but hides from
// --help (commands/build.go:618-686 and cobra's help flag).
var hiddenBuildFlags = []string{
	"compress", "cpu-period", "cpu-quota", "cpu-shares", "cpuset-cpus",
	"cpuset-mems", "force-rm", "help", "isolation", "memory", "memory-swap",
	"print", "rm", "security-opt", "squash",
}

func TestFlagTableMatchesHelpFixture(t *testing.T) {
	help := readHelpFlags(t, "build-help-v0.39.0.txt")

	table := map[string]Flag{}
	for _, f := range BuildFlags {
		if _, dup := table[f.Long]; dup {
			t.Errorf("--%s listed twice in BuildFlags", f.Long)
		}
		table[f.Long] = f
	}

	for name, h := range help {
		f, ok := table[name]
		if !ok {
			t.Errorf("--%s is in the help fixture but not in BuildFlags", name)
			continue
		}
		if f.Hidden {
			t.Errorf("--%s is shown by --help but marked hidden", name)
		}
		if f.Short != h.short {
			t.Errorf("--%s short = %q, help shows %q", name, f.Short, h.short)
		}
		switch {
		case h.typeName != "" && f.Kind != FlagValue:
			t.Errorf("--%s kind = %v, help shows a %q value", name, f.Kind, h.typeName)
		case h.typeName == "" && f.Kind == FlagValue:
			t.Errorf("--%s kind = FlagValue, help shows no value", name)
		}
	}

	hidden := map[string]bool{}
	for _, name := range hiddenBuildFlags {
		hidden[name] = true
	}
	for name, f := range table {
		_, inHelp := help[name]
		switch {
		case f.Hidden && !hidden[name]:
			t.Errorf("--%s is hidden in BuildFlags but not in hiddenBuildFlags", name)
		case !f.Hidden && !inHelp:
			t.Errorf("--%s is in BuildFlags but not in the help fixture", name)
		}
	}
	var missing []string
	for name := range hidden {
		if f, ok := table[name]; !ok || !f.Hidden {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("hidden flags missing from BuildFlags or not marked hidden: %v", missing)
	}
}

func TestFlagTableKinds(t *testing.T) {
	want := map[string]FlagKind{
		"check":    FlagOptionalValue, // NoOptDefVal "true"
		"call":     FlagValue,
		"print":    FlagValue,
		"memory":   FlagValue,
		"load":     FlagBool,
		"quiet":    FlagBool,
		"debug":    FlagBool,
		"rm":       FlagBool,
		"shm-size": FlagValue,
		"ulimit":   FlagValue,
	}
	for name, kind := range want {
		f, ok := lookupLong(name)
		if !ok {
			t.Errorf("--%s missing", name)
			continue
		}
		if f.Kind != kind {
			t.Errorf("--%s kind = %v, want %v", name, f.Kind, kind)
		}
	}
	for short, long := range map[string]string{"m": "memory", "c": "cpu-shares", "q": "quiet", "D": "debug", "h": "help"} {
		f, ok := lookupShort(short[0])
		if !ok || f.Long != long {
			t.Errorf("-%s resolves to %+v, want --%s", short, f, long)
		}
	}
}
