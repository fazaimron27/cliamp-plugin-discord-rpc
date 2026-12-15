package platform_test

// This file pins the process-executable lookup the updater uses to find the
// Cliamp that owns a socket. The running test binary is the one process whose
// path the test can name without guessing, so it exercises the real process
// table rather than a fixture.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/platform"
)

// A live process resolves to an absolute path to a file that exists, which is
// what the updater needs before it can treat the result as a player.
func TestProcessExecutableFindsTheRunningTest(t *testing.T) {
	path, err := platform.ProcessExecutable(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(path) {
		t.Fatalf("ProcessExecutable() = %q, want an absolute path", path)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("ProcessExecutable() = %q, which is not a file: %v", path, err)
	}
}

// An ID that cannot name a process is an error rather than an empty path, so a
// malformed pid file is refused where it is read instead of being mistaken for
// a running player named "".
func TestProcessExecutableRejectsImpossiblePIDs(t *testing.T) {
	for _, pid := range []int{0, -1, 1 << 30} {
		if path, err := platform.ProcessExecutable(pid); err == nil {
			t.Errorf("ProcessExecutable(%d) = %q, want an error", pid, path)
		}
	}
}
