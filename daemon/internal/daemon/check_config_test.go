package daemon

// This file holds the config probe of the --check report: what it says about a
// file it can read, one it cannot, and the keys 2.0 no longer reads.

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/config"
)

// runCheckReport runs the diagnostic and returns its exit code with the report.
func runCheckReport(t *testing.T, cfg config.Config) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := check(context.Background(), cfg, newFakeDiscord(), fakeValidator{}, &out)
	return code, out.String()
}

// A transport or state_path key is reported on the config line: 2.0 ignores both,
// and the user should learn the name while the key is still in their file. The
// socket is absent on purpose, so this test does not need a Cliamp to answer.
func TestCheckWarnsOnIgnoredLegacySettings(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	data := "[plugins.discord-rpc]\ntransport = \"file\"\nstate_path = \"/tmp/rpc-state.json\"\n"
	if err := os.WriteFile(configPath, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := config.Config{
		ApplicationID:     config.DefaultApplicationID,
		CliampConfig:      configPath,
		CliampSocket:      filepath.Join(dir, "absent.sock"),
		LastFMAPIKey:      "configured-key",
		TransportFromFile: "file",
		StatePathFromFile: "/tmp/rpc-state.json",
	}

	_, report := runCheckReport(t, cfg)
	line, ok := lineFor(report, "config")
	if !ok {
		t.Fatalf("the report has no config line:\n%s", report)
	}
	if !strings.Contains(line, "warn") {
		t.Fatalf("config line = %q, want warn", line)
	}
	for _, want := range []string{"transport", "state_path", "2.0"} {
		if !strings.Contains(line, want) {
			t.Errorf("config line = %q, want it to name %q", line, want)
		}
	}
}
