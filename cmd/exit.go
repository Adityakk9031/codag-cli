package cmd

import (
	"errors"
	"fmt"
)

// exitCodeError propagates a wrapped child's exit code up through Execute
// instead of calling os.Exit mid-command, so analytics still flush. It is
// a child failure, not a CLI failure — Execute and main treat it as such.
type exitCodeError struct{ code int }

func (e exitCodeError) Error() string {
	return fmt.Sprintf("wrapped command exited with status %d", e.code)
}

// ChildExitCode reports the exit code carried by err when it is a wrapped
// child's exit status. main uses it to propagate the code silently (the
// child's output was already streamed) instead of printing "error: ...".
func ChildExitCode(err error) (int, bool) {
	var ec exitCodeError
	if errors.As(err, &ec) {
		return ec.code, true
	}
	return 0, false
}
