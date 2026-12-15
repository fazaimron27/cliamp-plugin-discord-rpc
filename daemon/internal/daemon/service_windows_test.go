//go:build windows

package daemon

// This file tests the Windows service seam: a running task is stopped and
// started, a stopped task is left alone, and the three ways the restart can fail
// are warnings rather than failed installs. It runs only on Windows, where the
// implementation is compiled.

import (
	"context"
	"strings"
	"testing"
)

// The restart goes through PowerShell, which is the host the installer already
// needs, and reports the task by the name the installer registered.
func TestServiceRestartRestartsARunningTask(t *testing.T) {
	h := newHarness()
	h.run.output = []byte("restarted\n")

	serviceRestart(context.Background(), h.deps, &h.out)

	if got := h.run.commands(); len(got) != 1 || !strings.HasPrefix(got[0], "powershell -NoProfile -NonInteractive -Command ") {
		t.Fatalf("commands = %v, want one PowerShell restart", got)
	}
	if !strings.Contains(h.out.String(), "restarted cliamp-rpcd") {
		t.Fatalf("report does not say the task restarted:\n%s", h.out.String())
	}
}

// A stopped task is not the restart's to start, the same decision systemctl
// try-restart makes for a stopped unit.
func TestServiceRestartLeavesAStoppedTaskAlone(t *testing.T) {
	h := newHarness()
	h.run.output = []byte("stopped\n")

	serviceRestart(context.Background(), h.deps, &h.out)

	if !strings.Contains(h.out.String(), "was not running; nothing to restart") {
		t.Fatalf("report does not leave the stopped task alone:\n%s", h.out.String())
	}
}

// A missing PowerShell, a failed command, and an answer the script does not
// define are all warnings: the release is installed and the user can start the
// daemon themselves.
func TestServiceRestartWarnsWhenItCannotRun(t *testing.T) {
	tests := []struct {
		name     string
		lookPath func(string) (string, error)
		failAt   int
		output   []byte
	}{
		{"no PowerShell", lookPathWithout("powershell", "pwsh"), 0, nil},
		{"PowerShell refused", lookPathWithout(), 1, []byte("access denied\n")},
		{"unexpected answer", lookPathWithout(), 0, []byte("unknown\n")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness()
			h.deps.lookPath = test.lookPath
			h.run.failAt = test.failAt
			h.run.output = test.output

			serviceRestart(context.Background(), h.deps, &h.out)

			if !strings.Contains(h.out.String(), "was not restarted") {
				t.Fatalf("report does not warn about the restart:\n%s", h.out.String())
			}
		})
	}
}
