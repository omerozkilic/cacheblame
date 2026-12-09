package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestBinaryOmitsTemplateExecution guards binary size. When a reachable
// text/template executes a template, it calls reflect.Value.MethodByName with
// a name known only at run time, and the linker must then keep every exported
// method of every reachable type. cobra only executes templates when a custom
// usage, help or version template is set; one such call added about 1.5 MB.
func TestBinaryOmitsTemplateExecution(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "cacheblame")
	build := exec.Command("go", "build", "-trimpath", "-o", bin, ".")
	build.Env = append(build.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	out, err := exec.Command("go", "tool", "nm", bin).Output()
	if err != nil {
		t.Fatalf("go tool nm: %v", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasSuffix(line, " text/template.(*state).evalField") {
			t.Fatalf("binary links template execution: %s", strings.TrimSpace(line))
		}
	}
}
