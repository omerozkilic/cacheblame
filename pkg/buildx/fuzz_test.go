package buildx

import (
	"fmt"
	"strings"
	"testing"
)

func FuzzParseArgs(f *testing.F) {
	for _, seed := range []string{
		".",
		"-t\x00x\x00.",
		"-qtx\x00.",
		"--build-arg\x00A=1\x00--build-arg\x00B\x00.",
		"-o\x00-\x00-",
		"--output\x00type=oci,\"dest=a,b\"\x00.",
		"--future\x00x\x00.",
		"--\x00--weird",
		"-zq\x00.",
		"--call=outline\x00https://example.com/x.git#main",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(_ *testing.T, joined string) {
		args := strings.Split(joined, "\x00")
		env := func(k string) string { return "env-" + k }
		inv, err := ParseArgs(args, env)
		if err != nil {
			return
		}
		_ = inv.Argv("meta.json")
		_ = inv.BuildArgValues()
		_ = fmt.Sprintf("%v %+v %#v", inv, inv, inv)
	})
}
