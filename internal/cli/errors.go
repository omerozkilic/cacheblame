package cli

import (
	"fmt"
	"strings"
)

// ExitError asks Run to exit with Code. When Err is nil, Run prints nothing;
// otherwise it prints "Error: <Err>" to stderr.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string {
	if e.Err == nil {
		return fmt.Sprintf("exit status %d", e.Code)
	}
	return e.Err.Error()
}

func (e *ExitError) Unwrap() error { return e.Err }

// checkFormat reports an error when format is not one of the formats the
// command supports.
func checkFormat(command, format string, allowed ...string) error {
	for _, a := range allowed {
		if format == a {
			return nil
		}
	}
	return fmt.Errorf("unsupported format %q for %s (want %s)", format, command, joinOr(allowed))
}

// joinOr renders a list as "a", "a or b" or "a, b or c".
func joinOr(items []string) string {
	if len(items) <= 1 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " or " + items[len(items)-1]
}
