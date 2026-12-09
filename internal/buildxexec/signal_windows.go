//go:build windows

package buildxexec

import (
	"os"
	"syscall"
)

// forwardedSignals are the signals Stream relays to docker. On Windows Go
// delivers Ctrl+C and Ctrl+Break as os.Interrupt and console close, logoff
// and shutdown as SIGTERM.
var forwardedSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

// forward stops the child. Windows cannot send a signal to another process,
// so this is best effort: Process.Kill ends docker at once, and the buildx
// plugin it started may only notice when its console closes.
func forward(p *os.Process, _ os.Signal) error { return p.Kill() }

// exitStatus returns the child's exit code.
func exitStatus(ps *os.ProcessState) int { return ps.ExitCode() }
