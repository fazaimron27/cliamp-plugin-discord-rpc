package platform

// This file removes the backup a self-replace leaves beside the running binary.
// Windows keeps a running executable locked, so the installer moves the old one
// aside and deletes it only after the process has exited; the next start is that
// after. Removing a file that is not there is the ordinary case on every other
// platform, so the caller does not branch.

import (
	"os"
	"path/filepath"
)

// StaleBackupPath returns the path a self-replace uses for the binary it moved
// aside, which sits beside the executable so a rename stays on one filesystem.
func StaleBackupPath(executable string) string {
	return filepath.Join(filepath.Dir(executable), "."+filepath.Base(executable)+".old")
}

// RemoveStaleBackup deletes the backup left beside executable, if one exists.
//
// It reports nothing: a backup that cannot be removed is still locked by another
// process, and the next start tries again. Nothing the daemon does depends on
// the file, so a failure is not a reason to stop.
func RemoveStaleBackup(executable string) {
	_ = os.Remove(StaleBackupPath(executable))
}

// RemoveOwnStaleBackup removes the backup left beside the running binary. It
// takes no argument because the only executable this process may clean up after
// is its own, and resolving it is the one thing that can fail.
func RemoveOwnStaleBackup() {
	executable, err := os.Executable()
	if err != nil {
		return
	}
	RemoveStaleBackup(executable)
}
