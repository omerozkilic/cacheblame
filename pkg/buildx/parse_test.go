package buildx

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func noEnv(string) string { return "" }

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestParseArgsContext(t *testing.T) {
	tests := []struct {
		args              []string
		context, kind     string
		file, target      string
		buildArgNames     []string
		wantNoCache       bool
		wantNoCacheFilter []string
	}{
		{args: []string{"."}, context: ".", kind: "local"},
		{args: []string{"-t", "x", "."}, context: ".", kind: "local"},
		{args: []string{"--tag=x", "."}, context: ".", kind: "local"},
		{args: []string{"-tx", "."}, context: ".", kind: "local"},
		{args: []string{"-t=x", "."}, context: ".", kind: "local"},
		{args: []string{"-f", "Dockerfile.dev", "ctx"}, context: "ctx", kind: "local", file: "Dockerfile.dev"},
		{args: []string{"ctx", "-f", "Dockerfile.dev"}, context: "ctx", kind: "local", file: "Dockerfile.dev"},
		{args: []string{"-qf", "Dockerfile.dev", "ctx"}, context: "ctx", kind: "local", file: "Dockerfile.dev"},
		{args: []string{"--file=-", "."}, context: ".", kind: "local", file: "-"},
		{args: []string{"--target", "deps", "--load", "."}, context: ".", kind: "local", target: "deps"},
		{args: []string{"--load", "--target=a", "--target=b", "."}, context: ".", kind: "local", target: "b"},
		{args: []string{"--build-arg", "A=1", "--build-arg", "B", "."}, context: ".", kind: "local", buildArgNames: []string{"A"}},
		{args: []string{"--build-arg=B=2", "--build-arg", "A=1", "."}, context: ".", kind: "local", buildArgNames: []string{"A", "B"}},
		{args: []string{"--no-cache", "--no-cache-filter", "build", "."}, context: ".", kind: "local", wantNoCache: true, wantNoCacheFilter: []string{"build"}},
		{args: []string{"--no-cache=false", "."}, context: ".", kind: "local"},
		{args: []string{"--check=false", "."}, context: ".", kind: "local"},
		{args: []string{"-"}, context: "-", kind: "stdin"},
		{args: []string{"-t", "x", "-"}, context: "-", kind: "stdin"},
		{args: []string{"--", "-"}, context: "-", kind: "stdin"},
		{args: []string{"--", "--weird-dir"}, context: "--weird-dir", kind: "local"},
		{args: []string{"https://example.com/context.tar.gz"}, context: "https://example.com/context.tar.gz", kind: "url"},
		{args: []string{"http://example.com/Dockerfile"}, context: "http://example.com/Dockerfile", kind: "url"},
		{args: []string{"https://example.com/x/y.git#main"}, context: "https://example.com/x/y.git#main", kind: "git"},
		{args: []string{"git@example.com:x/y.git"}, context: "git@example.com:x/y.git", kind: "git"},
		{args: []string{"github.com/x/y.git#main"}, context: "github.com/x/y.git#main", kind: "git"},
		{args: []string{"ssh://git@example.com/x/y.git"}, context: "ssh://git@example.com/x/y.git", kind: "git"},
		{args: []string{"git://example.com/x/y.git"}, context: "git://example.com/x/y.git", kind: "git"},
		{args: []string{"./github.com/x"}, context: "./github.com/x", kind: "local"},
		{args: []string{"--load"}, context: "", kind: ""},
		{args: nil, context: "", kind: ""},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			inv, err := ParseArgs(tt.args, noEnv)
			if err != nil {
				t.Fatalf("ParseArgs: %v", err)
			}
			if inv.Context != tt.context || inv.ContextKind != tt.kind {
				t.Errorf("context = %q (%q), want %q (%q)", inv.Context, inv.ContextKind, tt.context, tt.kind)
			}
			if inv.File != tt.file {
				t.Errorf("File = %q, want %q", inv.File, tt.file)
			}
			if inv.Target != tt.target {
				t.Errorf("Target = %q, want %q", inv.Target, tt.target)
			}
			if !reflect.DeepEqual(inv.BuildArgNames, tt.buildArgNames) {
				t.Errorf("BuildArgNames = %q, want %q", inv.BuildArgNames, tt.buildArgNames)
			}
			if inv.NoCache != tt.wantNoCache || !reflect.DeepEqual(inv.NoCacheFilter, tt.wantNoCacheFilter) {
				t.Errorf("NoCache = %v %q, want %v %q", inv.NoCache, inv.NoCacheFilter, tt.wantNoCache, tt.wantNoCacheFilter)
			}
			if !reflect.DeepEqual(inv.Args, tt.args) {
				t.Errorf("Args = %q, want the input verbatim", inv.Args)
			}
		})
	}
}

func TestParseArgsFields(t *testing.T) {
	inv, err := ParseArgs([]string{
		"--build-context", "src=../src", "--build-context=tools=docker-image://alpine",
		"--cache-from", "type=local,src=cache", "--cache-to=type=inline",
		"--builder", "b1", "--progress", "plain", "--metadata-file", "meta.json", "-q", ".",
	}, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"src", "tools"}; !reflect.DeepEqual(inv.NamedContexts, want) {
		t.Errorf("NamedContexts = %q, want %q", inv.NamedContexts, want)
	}
	if want := []string{"type=local,src=cache"}; !reflect.DeepEqual(inv.CacheFrom, want) {
		t.Errorf("CacheFrom = %q, want %q", inv.CacheFrom, want)
	}
	if want := []string{"type=inline"}; !reflect.DeepEqual(inv.CacheTo, want) {
		t.Errorf("CacheTo = %q, want %q", inv.CacheTo, want)
	}
	if inv.Builder != "b1" || inv.Progress != "plain" || inv.MetadataFile != "meta.json" || !inv.Quiet {
		t.Errorf("Builder %q Progress %q MetadataFile %q Quiet %v", inv.Builder, inv.Progress, inv.MetadataFile, inv.Quiet)
	}
}

func TestBuilderFromEnv(t *testing.T) {
	env := envOf(map[string]string{"BUILDX_BUILDER": "from-env"})
	inv, err := ParseArgs([]string{"."}, env)
	if err != nil {
		t.Fatal(err)
	}
	if inv.Builder != "from-env" {
		t.Errorf("Builder = %q, want from-env", inv.Builder)
	}
	inv, err = ParseArgs([]string{"--builder=flag", "."}, env)
	if err != nil {
		t.Fatal(err)
	}
	if inv.Builder != "flag" {
		t.Errorf("Builder = %q, want flag", inv.Builder)
	}
}

func TestParseArgsAmbiguous(t *testing.T) {
	_, err := ParseArgs([]string{"--future", "x", "."}, noEnv)
	if err == nil || !strings.Contains(err.Error(), "--future=value") {
		t.Fatalf("err = %v, want one asking for --future=value", err)
	}

	_, err = ParseArgs([]string{"--future", "synthetic-1", "."}, noEnv)
	if err == nil || strings.Contains(err.Error(), "synthetic-1") {
		t.Errorf("err = %v, want an error that does not echo the argument", err)
	}

	_, err = ParseArgs([]string{"--future", "-"}, noEnv)
	if err == nil || !strings.Contains(err.Error(), "--future=value") {
		t.Errorf("err = %v, want one asking for --future=value", err)
	}

	_, err = ParseArgs([]string{"-z", "x", "."}, noEnv)
	if err == nil || !strings.Contains(err.Error(), "-z=value") {
		t.Errorf("err = %v, want one asking for -z=value", err)
	}

	_, err = ParseArgs([]string{"-zq", "."}, noEnv)
	if err == nil || !strings.Contains(err.Error(), "-z=value") {
		t.Errorf("err = %v, want one asking for -z=value", err)
	}

	// Unknown flags that cannot swallow the context are passed through.
	for _, args := range [][]string{
		{"--future=x", "."},
		{"--future", "--load", "."},
		{".", "--future"},
		{"-z=x", "."},
		{".", "-z"},
	} {
		inv, err := ParseArgs(args, noEnv)
		if err != nil {
			t.Errorf("%q: %v", args, err)
			continue
		}
		if inv.Context != "." {
			t.Errorf("%q: Context = %q, want .", args, inv.Context)
		}
	}
}

func TestParseArgsErrors(t *testing.T) {
	for _, args := range [][]string{
		{".", "--target"},          // missing value
		{"-t"},                     // missing value
		{"a", "b"},                 // two contexts
		{"--build-arg", "=v", "."}, // empty key
		{"--load=maybe", "."},      // bad bool
	} {
		if _, err := ParseArgs(args, noEnv); err == nil {
			t.Errorf("%q: want an error", args)
		}
	}
}

func TestParseArgsErrorsHideValues(t *testing.T) {
	_, err := ParseArgs([]string{"--build-arg", "=synthetic-1", "."}, noEnv)
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), "synthetic-1") {
		t.Errorf("error leaks the value: %v", err)
	}
	_, err = ParseArgs([]string{"--load=synthetic-1", "."}, noEnv)
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), "synthetic-1") {
		t.Errorf("error leaks the value: %v", err)
	}
}

func TestParseArgsRejected(t *testing.T) {
	tests := map[string][]string{
		"--call":  {"--call=outline", "."},
		"--check": {"--check", "."},
		"--print": {"--print", "outline", "."},
	}
	for want, args := range tests {
		inv, err := ParseArgs(args, noEnv)
		if err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		if inv.Rejected != want {
			t.Errorf("%q: Rejected = %q, want %q", args, inv.Rejected, want)
		}
		if inv.Context != "." {
			t.Errorf("%q: Context = %q, want .", args, inv.Context)
		}
	}
	inv, err := ParseArgs([]string{"--load", "."}, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if inv.Rejected != "" {
		t.Errorf("Rejected = %q, want empty", inv.Rejected)
	}
}

func TestStdoutConflict(t *testing.T) {
	tests := []struct {
		args []string
		want bool
	}{
		{[]string{"-q", "."}, true},
		{[]string{"--quiet", "."}, true},
		{[]string{"-o", "-", "."}, true},
		{[]string{"-o-", "."}, true},
		{[]string{"--output", "type=tar,dest=-", "."}, true},
		{[]string{"--output", "type=tar", "."}, true},
		{[]string{"--output", "type=oci", "."}, true},
		{[]string{"--output=type=docker,dest=-", "."}, true},
		{[]string{"--output", `"type=oci","name=x"`, "."}, true},
		{[]string{"-o", "type=cacheonly", "."}, false},
		{[]string{"--load", "."}, false},
		{[]string{"--push", "."}, false},
		{[]string{"-o", "type=local,dest=out", "."}, false},
		{[]string{"-o", "out", "."}, false},
		{[]string{"-o", "type=docker", "."}, false},
		{[]string{"-o", "type=oci,tar=false,dest=dir", "."}, false},
		{[]string{"-o", "type=tar,dest=out.tar", "."}, false},
		{[]string{"--quiet=false", "."}, false},
		{[]string{"-t", "q", "."}, false},
		{[]string{"."}, false},
	}
	for _, tt := range tests {
		inv, err := ParseArgs(tt.args, noEnv)
		if err != nil {
			t.Fatalf("%q: %v", tt.args, err)
		}
		if inv.StdoutUsed != tt.want {
			t.Errorf("%q: StdoutUsed = %v, want %v", tt.args, inv.StdoutUsed, tt.want)
		}
	}
}

func TestPlatformsFromEnv(t *testing.T) {
	env := envOf(map[string]string{"DOCKER_DEFAULT_PLATFORM": "linux/arm64"})
	inv, err := ParseArgs([]string{"."}, env)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"linux/arm64"}; !reflect.DeepEqual(inv.Platforms, want) {
		t.Errorf("Platforms = %q, want %q", inv.Platforms, want)
	}

	inv, err = ParseArgs([]string{"--platform", "linux/amd64,linux/386", "--platform=linux/arm/v7", "."}, env)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"linux/amd64", "linux/386", "linux/arm/v7"}; !reflect.DeepEqual(inv.Platforms, want) {
		t.Errorf("Platforms = %q, want %q", inv.Platforms, want)
	}

	inv, err = ParseArgs([]string{"."}, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if inv.Platforms != nil {
		t.Errorf("Platforms = %q, want nil", inv.Platforms)
	}
}

func TestBuildArgValues(t *testing.T) {
	env := envOf(map[string]string{"FROM_ENV": "env-value", "SOURCE_DATE_EPOCH": "1700000000"})
	inv, err := ParseArgs([]string{
		"--build-arg", "A=1", "--build-arg", "A=2", "--build-arg", "EMPTY=",
		"--build-arg", "FROM_ENV", "--build-arg", "UNSET", "--build-arg=EQ=a=b", ".",
	}, env)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"A": "2", "EMPTY": "", "FROM_ENV": "env-value", "EQ": "a=b", "SOURCE_DATE_EPOCH": "1700000000"}
	got := inv.BuildArgValues()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("BuildArgValues = %v, want %v", got, want)
	}
	if names := []string{"A", "EMPTY", "EQ", "FROM_ENV", "SOURCE_DATE_EPOCH"}; !reflect.DeepEqual(inv.BuildArgNames, names) {
		t.Errorf("BuildArgNames = %q, want %q", inv.BuildArgNames, names)
	}
	got["A"] = "mutated"
	if inv.BuildArgValues()["A"] != "2" {
		t.Error("BuildArgValues returned the internal map")
	}

	// An explicit SOURCE_DATE_EPOCH wins over the environment.
	inv, err = ParseArgs([]string{"--build-arg", "SOURCE_DATE_EPOCH=1", "."}, env)
	if err != nil {
		t.Fatal(err)
	}
	if v := inv.BuildArgValues()["SOURCE_DATE_EPOCH"]; v != "1" {
		t.Errorf("SOURCE_DATE_EPOCH = %q, want 1", v)
	}
}

func TestArgvReplacesProgressAndMetadata(t *testing.T) {
	tests := []struct {
		args []string
		want []string
	}{
		{
			args: []string{"--progress", "plain", "-q", "--metadata-file", "m.json", "-t", "x", "."},
			want: []string{"-t", "x", "."},
		},
		{
			args: []string{"--progress=tty", "--quiet", "--metadata-file=m.json", "."},
			want: []string{"."},
		},
		{
			args: []string{"-qt", "x", "."},
			want: []string{"-t", "x", "."},
		},
		{
			args: []string{"-tq", "."}, // -t with value "q": nothing to remove
			want: []string{"-tq", "."},
		},
		{
			args: []string{"-Dq", "--load", "."},
			want: []string{"-D", "--load", "."},
		},
		{
			args: []string{"--build-arg", "A=synthetic-1", "--", "--progress"},
			want: []string{"--build-arg", "A=synthetic-1", "--", "--progress"},
		},
	}
	for _, tt := range tests {
		inv, err := ParseArgs(tt.args, noEnv)
		if err != nil {
			t.Fatalf("%q: %v", tt.args, err)
		}
		got := inv.Argv("tmp/meta.json")
		want := append([]string{"buildx", "build", "--progress=rawjson", "--metadata-file", "tmp/meta.json"}, tt.want...)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q: Argv = %q, want %q", tt.args, got, want)
		}
		if !reflect.DeepEqual(inv.Args, tt.args) {
			t.Errorf("%q: Argv modified Args to %q", tt.args, inv.Args)
		}
	}
}

func TestInvocationFormatHidesValues(t *testing.T) {
	inv, err := ParseArgs([]string{
		"--build-arg", "A=synthetic-1", "--build-arg=B=synthetic-1",
		"--cache-from", "type=s3,secret_access_key=synthetic-1", "--target", "app", ".",
	}, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		for _, v := range []any{inv, *inv} {
			out := fmt.Sprintf(verb, v)
			if strings.Contains(out, "synthetic-1") {
				t.Errorf("%s of %T leaks a value: %s", verb, v, out)
			}
			if !strings.Contains(out, "A") || !strings.Contains(out, "app") {
				t.Errorf("%s of %T = %s, want build-arg names and the target", verb, v, out)
			}
		}
	}
	if s := inv.String(); strings.Contains(s, "synthetic-1") {
		t.Errorf("String leaks a value: %s", s)
	}
	if s := inv.GoString(); strings.Contains(s, "synthetic-1") {
		t.Errorf("GoString leaks a value: %s", s)
	}
}
