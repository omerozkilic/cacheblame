//go:build !windows

package buildxexec

import (
	"os"
	"syscall"
)

// forwardedSignals are the signals Stream relays to docker.
var forwardedSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

// forward relays sig to the child. docker forwards it to the buildx plugin,
// which cancels the build and exits.
func forward(p *os.Process, sig os.Signal) error { return p.Signal(sig) }

// exitStatus returns the child's exit code, or 128+N when signal N killed it.
func exitStatus(ps *os.ProcessState) int {
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ps.ExitCode()
}
