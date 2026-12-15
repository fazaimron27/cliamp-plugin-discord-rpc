//go:build !linux && !windows && !darwin

package platform

// This file answers the process lookup for platforms without an implementation
// yet. The caller's PATH fallback is what runs there; a supported platform gets
// its own file rather than sharing this one.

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
