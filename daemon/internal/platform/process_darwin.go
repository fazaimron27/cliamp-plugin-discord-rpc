//go:build darwin

package platform

// This file reads a process's executable with the sysctl macOS publishes for it.
// There is no /proc entry to follow, and ps truncates the command name, so
// kern.proc.pathname is the call that answers with the full path.

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// ProcessExecutable returns the executable of the process with pid. A process
// that has exited, an unreadable path, and an impossible id are all errors, so
// the caller can fall back to PATH rather than trusting an empty answer.
func ProcessExecutable(pid int) (string, error) {
	if pid <= 0 {
		return "", fmt.Errorf("invalid process id %d", pid)
	}
	path, err := unix.SysctlArgs("kern.proc.pathname", pid)
	if err != nil {
		return "", fmt.Errorf("query process %d executable: %w", pid, err)
	}
	if path == "" {
		return "", fmt.Errorf("process %d has no executable path", pid)
	}
	return path, nil
}
