//go:build darwin

package daemon

// This file tests the macOS service seam: a loaded agent is restarted, an agent
// that is not loaded is left alone, and the ways the restart can fail are
// warnings rather than failed installs. It runs only on macOS, where the
// implementation is compiled.

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
)

// launchTarget names the job in the user's GUI domain, which is where the
// installer and the updater both address it.
func launchTarget() string {
	return fmt.Sprintf("gui/%d/%s", os.Getuid(), serviceName)
}

// A loaded agent is restarted in place, and the report names the label rather
// than a unit file.
func TestServiceRestartRestartsALoadedAgent(t *testing.T) {
	h := newHarness()

	serviceRestart(context.Background(), h.deps, &h.out)

	want := []string{
		"launchctl print " + launchTarget(),
		"launchctl kickstart -k " + launchTarget(),
	}
	got := h.run.commands()
	if len(got) != len(want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("command %d = %q, want %q", index, got[index], want[index])
		}
	}
	if !strings.Contains(h.out.String(), "restarted "+serviceName) {
		t.Fatalf("report does not say the agent restarted:\n%s", h.out.String())
	}
}

// An agent that was never loaded is not the restart's to start, the same
// decision systemctl try-restart makes for a stopped unit.
func TestServiceRestartLeavesAnUnloadedAgentAlone(t *testing.T) {
	h := newHarness()
	h.run.failAt = 1

	serviceRestart(context.Background(), h.deps, &h.out)

	if got := h.run.commands(); len(got) != 1 {
		t.Fatalf("commands = %v, want the loaded-state check alone", got)
	}
	if !strings.Contains(h.out.String(), "was not running; nothing to restart") {
		t.Fatalf("report does not leave the unloaded agent alone:\n%s", h.out.String())
	}
}

// A missing launchctl, a refused kickstart, and output with no useful answer are
// all warnings: the release is installed and the user can start the daemon
// themselves.
func TestServiceRestartWarnsWhenItCannotRun(t *testing.T) {
	tests := []struct {
		name     string
		lookPath func(string) (string, error)
		failAt   int
	}{
		{"no launchctl", lookPathWithout("launchctl"), 0},
		{"kickstart refused", lookPathWithout(), 2},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness()
			h.deps.lookPath = test.lookPath
			h.run.failAt = test.failAt

			serviceRestart(context.Background(), h.deps, &h.out)

			if !strings.Contains(h.out.String(), "was not restarted") {
				t.Fatalf("report does not warn about the restart:\n%s", h.out.String())
			}
		})
	}
}
