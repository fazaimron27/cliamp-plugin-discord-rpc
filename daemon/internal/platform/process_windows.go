//go:build windows

package platform

// This file reads a process's executable with the Win32 process API. Windows
// has no /proc entry to read, and the path belongs to another process rather
// than to a file this one can open, so QueryFullProcessImageName is the call
// that answers it.

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// processPathBuffer is the size of the UTF-16 buffer QueryFullProcessImageName
// fills. It is the largest path an NT object manager name can hold, so a normal
// long path fits without a second call.
const processPathBuffer = 32768

// ProcessExecutable returns the executable of the process with pid. A process
// that has exited, an access denial, and an impossible id are all errors, so the
// caller can fall back to PATH rather than trusting an empty answer.
func ProcessExecutable(pid int) (string, error) {
	if pid <= 0 {
		return "", fmt.Errorf("invalid process id %d", pid)
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", fmt.Errorf("open process %d: %w", pid, err)
	}
	defer windows.CloseHandle(handle)

	buffer := make([]uint16, processPathBuffer)
	size := uint32(len(buffer))
	if err := windows.QueryFullProcessImageName(handle, 0, &buffer[0], &size); err != nil {
		return "", fmt.Errorf("query process %d executable: %w", pid, err)
	}
	return windows.UTF16ToString(buffer[:size]), nil
}
