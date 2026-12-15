package daemon

// This file holds the lines the daemon writes before it enters the loop.
// They are separated from Run because Run constructs Discord and starts the
// release check, while these lines are only a function of the config.

import (
	"strings"
	"testing"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/config"
)

// Each deprecated setting is named once at startup. logStartup is called once
// before the loop and never again, so a note printed here cannot repeat per
// event; the count still holds the function to one line per note.
func TestStartupLogsDeprecationNotesOnce(t *testing.T) {
	logs, logger := captureLog()
	cfg := config.Config{
		CliampSocket:      "/home/user/.config/cliamp/cliamp.sock",
		TransportFromFile: "file",
		StatePathFromFile: "/tmp/rpc-state.json",
		LastFMAPIKey:      "configured-key",
	}

	logStartup(logger, cfg)

	output := logs.String()
	for _, note := range cfg.DeprecationNotes() {
		if count := strings.Count(output, note); count != 1 {
			t.Fatalf("note logged %d times, want 1: %q\n%s", count, note, output)
		}
	}
	if !strings.Contains(output, "Cliamp IPC: /home/user/.config/cliamp/cliamp.sock") {
		t.Errorf("startup did not name the socket it will subscribe to:\n%s", output)
	}
}
