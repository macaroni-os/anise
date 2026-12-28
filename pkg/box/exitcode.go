/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package box

import (
	"errors"
	"os/exec"
	"syscall"
)

// ExitCode returns the exit code to use for the error returned by
// Run or Exec: the exit code of the command, 128+N if the command is
// been killed by the signal N or 1 for all the other errors.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		if code := exitErr.ExitCode(); code > 0 {
			return code
		}
	}

	return 1
}
