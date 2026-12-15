package daemon

// This file tests the optional log file: that a second run appends to the first
// rather than replacing it, that the file is created owner-only, and that a path
// whose directory is missing is reported rather than papered over.

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Two runs of the daemon share one log file, so the lines of the earlier run have
// to survive the second start.
func TestOpenLogAppendsAcrossRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cliamp-rpcd.log")

	first, err := OpenLog(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.WriteString("first run\n"); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	second, err := OpenLog(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := second.WriteString("second run\n"); err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), "first run\nsecond run\n"; got != want {
		t.Fatalf("log contents = %q, want %q", got, want)
	}
}

// A log file is created owner-only, because it can name the user's tracks and
// the paths the daemon read.
func TestOpenLogCreatesAnOwnerOnlyFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not report Unix permission bits")
	}
	path := filepath.Join(t.TempDir(), "cliamp-rpcd.log")

	file, err := OpenLog(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("mode = %#o, want 0600", mode)
	}
}

// A missing directory is a bad --log-file or a task that named one, so it is
// returned instead of silently creating a tree the user did not ask for.
func TestOpenLogRefusesAMissingDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "cliamp-rpcd.log")

	file, err := OpenLog(path)
	if err == nil {
		file.Close()
		t.Fatal("OpenLog created a file in a missing directory")
	}
}
