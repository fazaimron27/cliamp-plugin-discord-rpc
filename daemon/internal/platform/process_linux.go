//go:build linux

package platform

// This file reads a process's executable from procfs, where the Linux kernel
// publishes the target of the /proc/<pid>/exe link.

import (
	"fmt"
	"os"
)

// ProcessExecutable returns the executable of the process with pid. A process
// that has exited, an unreadable link, and an impossible id are all errors, so
// the caller can fall back to PATH rather than trusting an empty answer.
func ProcessExecutable(pid int) (string, error) {
	if pid <= 0 {
		return "", fmt.Errorf("invalid process id %d", pid)
	}
	return os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
}
