//go:build !linux && !windows

package platform

// This file answers the process lookup for platforms without an implementation
// yet. macOS has the same question to answer through kern.proc.pathname, and
// that answer arrives with the macOS runtime work; until then the caller's PATH
// fallback is what runs.

import (
	"fmt"
	"runtime"
)

// ProcessExecutable reports that this platform has no process lookup yet. It
// returns an error rather than an empty path so the caller's fallback is chosen
// deliberately instead of by accident.
func ProcessExecutable(pid int) (string, error) {
	return "", fmt.Errorf("process executable lookup is not implemented on %s", runtime.GOOS)
}
