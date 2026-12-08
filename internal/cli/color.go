package cli

import (
	"io"
	"os"
)

// useColor reports whether text output may be coloured: only when stdout is
// a character device and NO_COLOR is unset or empty (ADR-0014, D19).
func useColor(isCharDevice bool, noColor string) bool {
	return isCharDevice && noColor == ""
}

// isCharDevice reports whether w is an *os.File backed by a character device
// such as a terminal. Any other writer is not.
func isCharDevice(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
