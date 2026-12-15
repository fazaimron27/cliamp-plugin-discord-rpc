package platform

// This file tests the stale-backup cleanup: the path is the one a Windows
// self-replace writes, the file is removed when it exists, and a missing file is
// not an error the caller has to handle.

import (
	"os"
	"path/filepath"
	"testing"
)

// The backup sits beside the executable with a leading dot and an .old suffix,
// which is the name the installer's move-aside step leaves.
func TestStaleBackupPathSitsBesideTheExecutable(t *testing.T) {
	executable := filepath.Join("opt", "cliamp", "cliamp-rpcd.exe")
	want := filepath.Join("opt", "cliamp", ".cliamp-rpcd.exe.old")
	if got := StaleBackupPath(executable); got != want {
		t.Fatalf("StaleBackupPath = %q, want %q", got, want)
	}
}

// A backup from the previous run is deleted, so the next self-replace has a free
// name for the binary it moves aside.
func TestRemoveStaleBackupDeletesTheFile(t *testing.T) {
	executable := filepath.Join(t.TempDir(), "cliamp-rpcd")
	backup := StaleBackupPath(executable)
	if err := os.WriteFile(backup, []byte("previous"), 0o600); err != nil {
		t.Fatal(err)
	}

	RemoveStaleBackup(executable)

	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Fatalf("backup still exists after cleanup: %v", err)
	}
}

// The first run after a fresh install has no backup, which is not a condition
// the caller should have to test for.
func TestRemoveStaleBackupAcceptsAMissingFile(t *testing.T) {
	RemoveStaleBackup(filepath.Join(t.TempDir(), "cliamp-rpcd"))
}
