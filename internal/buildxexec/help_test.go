package buildxexec

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/buildx"
)

// helpFlagRE matches one flag line of `docker buildx build --help`:
// "  -f, --file string   Name of …" or "      --load   Shorthand …".
var helpFlagRE = regexp.MustCompile(`^\s+(?:-([A-Za-z]), )?--([a-z0-9-]+)(?: ([A-Za-z]+))?\s{2,}\S`)

// diffHelp compares buildx.BuildFlags with the visible flags of a
// `docker buildx build --help` text and describes each difference.
func diffHelp(help string) []string {
	type helpFlag struct{ short, typeName string }
	shown := map[string]helpFlag{}
	sc := bufio.NewScanner(strings.NewReader(help))
	for sc.Scan() {
		if m := helpFlagRE.FindStringSubmatch(sc.Text()); m != nil {
			shown[m[2]] = helpFlag{short: m[1], typeName: m[3]}
		}
	}
	if len(shown) == 0 {
		return []string{"no flags found in the help text"}
	}

	var diffs []string
	table := map[string]buildx.Flag{}
	for _, f := range buildx.BuildFlags {
		table[f.Long] = f
		if _, ok := shown[f.Long]; !ok && !f.Hidden {
			diffs = append(diffs, fmt.Sprintf("--%s is in BuildFlags but not shown by --help", f.Long))
		}
	}
	for name, h := range shown {
		f, ok := table[name]
		switch {
		case !ok:
			diffs = append(diffs, fmt.Sprintf("--%s is shown by --help but not in BuildFlags", name))
			continue
		case f.Hidden:
			diffs = append(diffs, fmt.Sprintf("--%s is shown by --help but marked hidden", name))
		}
		if f.Short != h.short {
			diffs = append(diffs, fmt.Sprintf("--%s short = %q, --help shows %q", name, f.Short, h.short))
		}
		if (h.typeName != "") != (f.Kind == buildx.FlagValue) {
			diffs = append(diffs, fmt.Sprintf("--%s kind = %v, --help shows value type %q", name, f.Kind, h.typeName))
		}
	}
	return diffs
}

func TestDiffHelpAgainstFixture(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "pkg", "buildx", "testdata", "build-help-v0.39.0.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if d := diffHelp(string(b)); len(d) > 0 {
		t.Fatalf("fixture differs from BuildFlags:\n%s", strings.Join(d, "\n"))
	}
	mutated := strings.Replace(string(b), "      --load ", "      --loadx", 1) + "\n      --future string   A new flag\n"
	d := strings.Join(diffHelp(mutated), "\n")
	for _, want := range []string{"--future is shown by --help but not in BuildFlags", "--load is in BuildFlags but not shown"} {
		if !strings.Contains(d, want) {
			t.Errorf("diff of a mutated help text lacks %q:\n%s", want, d)
		}
	}
}

// TestFlagTableMatchesInstalledBuildx diffs buildx.BuildFlags against the
// installed `docker buildx build --help`. It needs docker with buildx and
// runs only with CACHEBLAME_BUILDX_HELP=1 (the build-scenarios CI job).
func TestFlagTableMatchesInstalledBuildx(t *testing.T) {
	if os.Getenv("CACHEBLAME_BUILDX_HELP") != "1" {
		t.Skip("set CACHEBLAME_BUILDX_HELP=1 to diff the flag table against the installed buildx")
	}
	r, err := New(exec.LookPath)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	version, _, err := r.Output(ctx, []string{"buildx", "version"})
	if err != nil {
		t.Fatalf("docker buildx version: %v", err)
	}
	t.Logf("installed: %s", strings.TrimSpace(string(version)))
	help, stderr, err := r.Output(ctx, []string{"buildx", "build", "--help"})
	if err != nil {
		t.Fatalf("docker buildx build --help: %v: %s", err, stderr)
	}
	if d := diffHelp(string(help)); len(d) > 0 {
		t.Fatalf("buildx.BuildFlags differs from the installed buildx:\n%s", strings.Join(d, "\n"))
	}
}
