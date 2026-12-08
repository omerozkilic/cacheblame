package golden

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// recorder wraps a testing.TB and records failures instead of stopping the test.
type recorder struct {
	testing.TB
	failed bool
	msgs   []string
}

func (r *recorder) Helper() {}

func (r *recorder) Error(args ...any) { r.record(fmt.Sprint(args...)) }

func (r *recorder) Errorf(format string, args ...any) { r.record(fmt.Sprintf(format, args...)) }

func (r *recorder) Fatal(args ...any) { r.record(fmt.Sprint(args...)) }

func (r *recorder) Fatalf(format string, args ...any) { r.record(fmt.Sprintf(format, args...)) }

func (r *recorder) record(msg string) {
	r.failed = true
	r.msgs = append(r.msgs, msg)
}

func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "x.golden")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAssertEqual(t *testing.T) {
	path := writeFile(t, "a\nb\n")
	r := &recorder{TB: t}
	assert(r, path, []byte("a\nb\n"), false)
	if r.failed {
		t.Fatalf("unexpected failure: %v", r.msgs)
	}
}

func TestAssertMismatchReportsLine(t *testing.T) {
	path := writeFile(t, "a\nb\n")
	r := &recorder{TB: t}
	assert(r, path, []byte("a\nc\n"), false)
	if !r.failed {
		t.Fatal("expected failure")
	}
	msg := strings.Join(r.msgs, "\n")
	for _, want := range []string{"line 2", `"b"`, `"c"`} {
		if !strings.Contains(msg, want) {
			t.Errorf("failure message %q does not contain %q", msg, want)
		}
	}
}

func TestAssertMissingFileFails(t *testing.T) {
	r := &recorder{TB: t}
	assert(r, filepath.Join(t.TempDir(), "missing.golden"), []byte("a\n"), false)
	if !r.failed {
		t.Fatal("expected failure for a missing golden file")
	}
}

func TestAssertUpdateWritesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "x.golden")
	r := &recorder{TB: t}
	assert(r, path, []byte("hello\n"), true)
	if r.failed {
		t.Fatalf("unexpected failure: %v", r.msgs)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "hello\n" {
		t.Fatalf("file content = %q, want %q", got, "hello\n")
	}
}
