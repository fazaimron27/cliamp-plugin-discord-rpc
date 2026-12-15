//go:build darwin

package platform

// This file reads a process's executable from the arguments block the kernel
// records at exec time. There is no /proc entry to follow, ps truncates the
// command name, and current macOS rejects kern.proc.pathname with ENOENT, so
// kern.procargs2 is the sysctl that still answers with the full path.

import (
	"bytes"
	"fmt"

	"golang.org/x/sys/unix"
)

// procArgsHeader is the size of the argument count that opens
// kern.procargs2. The executable path follows it, NUL-terminated, before the
// argv strings.
const procArgsHeader = 4

// ProcessExecutable returns the executable of the process with pid. A process
// that has exited, an access denial, and an impossible id are all errors, so
// the caller can fall back to PATH rather than trusting an empty answer.
func ProcessExecutable(pid int) (string, error) {
	if pid <= 0 {
		return "", fmt.Errorf("invalid process id %d", pid)
	}
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return "", fmt.Errorf("query process %d executable: %w", pid, err)
	}
	if len(raw) <= procArgsHeader {
		return "", fmt.Errorf("process %d has no executable path", pid)
	}
	path := raw[procArgsHeader:]
	end := bytes.IndexByte(path, 0)
	if end <= 0 {
		return "", fmt.Errorf("process %d has no executable path", pid)
	}
	return string(path[:end]), nil
}
