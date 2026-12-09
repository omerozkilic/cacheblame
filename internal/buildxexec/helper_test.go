package buildxexec

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestHelperProcess is not a real test. When CB_HELPER=1 the test binary is
// re-executed as a fake `docker`: the arguments after "--" select what it
// does. It is skipped in a normal test run.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("CB_HELPER") != "1" {
		t.Skip("helper process for the Runner tests")
	}
	args := os.Args
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "helper: no command")
		os.Exit(98)
	}
	os.Exit(fakeDocker(args[1], args[2:]))
}

// fakeDocker runs one helper command and returns the exit status.
func fakeDocker(cmd string, args []string) int {
	switch cmd {
	case "replay": // replay FILE CODE: copy FILE to stderr, exit CODE
		b, err := os.ReadFile(args[0])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 97
		}
		_, _ = os.Stderr.Write(b)
		code, _ := strconv.Atoi(args[1])
		return code
	case "stdout": // stdout TEXT ERRTEXT: write TEXT to stdout and ERRTEXT to stderr
		_, _ = fmt.Fprint(os.Stdout, args[0])
		if len(args) > 1 {
			fmt.Fprint(os.Stderr, args[1])
		}
		return 0
	case "cat": // copy stdin to stdout
		_, _ = io.Copy(os.Stdout, os.Stdin)
		return 0
	case "env": // env NAME: print the variable
		_, _ = fmt.Fprint(os.Stdout, os.Getenv(args[0]))
		return 0
	case "longline": // longline N: one line of N bytes, then an unterminated line
		fmt.Fprintf(os.Stderr, "%s\r\nlast", strings.Repeat("x", mustAtoi(args[0])))
		return 0
	case "wait-signal": // wait for SIGINT or SIGTERM and exit 130 or 143
		c := make(chan os.Signal, 1)
		signal.Notify(c, os.Interrupt, syscall.SIGTERM)
		fmt.Fprintln(os.Stderr, "ready")
		select {
		case s := <-c:
			fmt.Fprintln(os.Stderr, "got", s)
			if s == syscall.SIGTERM {
				return 143
			}
			return 130
		case <-time.After(30 * time.Second):
			return 99
		}
	}
	fmt.Fprintln(os.Stderr, "helper: unknown command", cmd)
	return 98
}

func mustAtoi(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		panic(err)
	}
	return n
}

// helperRunner returns a Runner whose "docker" is this test binary acting as
// the helper process.
func helperRunner(t *testing.T) *Runner {
	t.Helper()
	t.Setenv("CB_HELPER", "1")
	t.Setenv("GORACE", "atexit_sleep_ms=0") // the race detector otherwise sleeps 1 s on exit
	return &Runner{Docker: os.Args[0], Stdin: strings.NewReader("")}
}

// helperArgs turns a helper command into the arguments the Runner passes.
func helperArgs(cmd ...string) []string {
	return append([]string{"-test.run=^TestHelperProcess$", "--"}, cmd...)
}
