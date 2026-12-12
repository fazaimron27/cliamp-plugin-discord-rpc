package playback_test

// This file is the Lua contract harness. The plugin is half this project's
// shipped surface and none of it is Go, so nothing else checks that what it
// publishes is what the daemon accepts; these tests run the real discord-rpc.lua
// against a stubbed Cliamp API and hold each payload to State's JSON tags and to
// Validate.
//
// luajit is optional locally but required in CI, where CLIAMP_REQUIRE_LUA turns
// a missing interpreter into a failure rather than a skip. Without that the
// suite would pass on a machine that never ran the contract, which is the one
// way it could report success without checking anything.

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/playback"
)

// publishedSnapshot is one call the plugin made to p:publish.
type publishedSnapshot struct {
	Topic   string          `json:"topic"`
	Retain  bool            `json:"retain"`
	Payload json.RawMessage `json:"payload"`
}

type pluginRun struct {
	Published []publishedSnapshot `json:"published"`
	Logs      []string            `json:"logs"`
}

// runScenario executes discord-rpc.lua under the stub harness and returns what
// it published.
func runScenario(t *testing.T, scenario string) pluginRun {
	t.Helper()

	interpreter, err := exec.LookPath("luajit")
	if err != nil {
		if os.Getenv("CLIAMP_REQUIRE_LUA") != "" {
			t.Fatalf("luajit is required but was not found in PATH: %v", err)
		}
		t.Skip("luajit not found; skipping the Lua plugin contract tests")
	}

	var stderr bytes.Buffer
	command := exec.Command(
		interpreter,
		filepath.Join("testdata", "lua", "run.lua"),
		filepath.Join("..", "..", "..", "discord-rpc.lua"),
		scenario,
	)
	command.Stderr = &stderr
	stdout, err := command.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Fatalf("scenario %s exited %d: %s", scenario, exit.ExitCode(), stderr.String())
		}
		t.Fatalf("running scenario %s: %v", scenario, err)
	}

	var run pluginRun
	if err := json.Unmarshal(stdout, &run); err != nil {
		t.Fatalf("decoding scenario %s output %q: %v", scenario, stdout, err)
	}
	return run
}

// luaOptionalKeys are snapshot fields the daemon accepts but the Lua plugin on
// Cliamp 2.5 cannot report: that host exposes no live flag and no stream title,
// so the plugin leaves both out. Every other key is required, so a field added
// to State fails this harness until the Lua plugin publishes it or the field is
// added here with a reason.
var luaOptionalKeys = map[string]bool{
	"live":         true,
	"stream_title": true,
}

// stateKeys reports the JSON keys playback.State accepts. Fields tagged
// `json:"-"` are derived by the daemon and are deliberately not part of the
// wire contract.
func stateKeys(t *testing.T) []string {
	t.Helper()
	stateType := reflect.TypeOf(playback.State{})
	keys := make([]string, 0, stateType.NumField())
	for i := 0; i < stateType.NumField(); i++ {
		tag := stateType.Field(i).Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		keys = append(keys, strings.Split(tag, ",")[0])
	}
	sort.Strings(keys)
	return keys
}

// Scenarios that must produce exactly one snapshot. Without this control the
// contract test below would pass vacuously on a plugin that publishes nothing.
func TestPluginPublishesKnownScenarios(t *testing.T) {
	for _, scenario := range []string{"playing", "quit"} {
		t.Run(scenario, func(t *testing.T) {
			run := runScenario(t, scenario)
			if len(run.Published) != 1 {
				t.Fatalf("published %d snapshots, want exactly 1", len(run.Published))
			}
			snapshot := run.Published[0]
			if snapshot.Topic != "playback" {
				t.Errorf("published to topic %q, want %q", snapshot.Topic, "playback")
			}
			if !snapshot.Retain {
				t.Error("published without retain, so the daemon would only see live snapshots")
			}
		})
	}
}

// TestPluginPayloadSatisfiesDaemonContract is the guard the audit asked for: a
// field renamed on either side of the Lua/Go boundary fails here, and a payload
// the daemon would reject never leaves the plugin.
func TestPluginPayloadSatisfiesDaemonContract(t *testing.T) {
	wantKeys := stateKeys(t)
	for _, scenario := range []string{"playing", "state-nil", "event-art", "all-nil", "quit"} {
		t.Run(scenario, func(t *testing.T) {
			run := runScenario(t, scenario)
			for index, snapshot := range run.Published {
				var state playback.State
				if err := json.Unmarshal(snapshot.Payload, &state); err != nil {
					t.Fatalf("snapshot %d: %v", index, err)
				}
				if err := state.Validate(); err != nil {
					t.Errorf("snapshot %d would be discarded by the daemon: %v\npayload: %s",
						index, err, snapshot.Payload)
				}

				var object map[string]json.RawMessage
				if err := json.Unmarshal(snapshot.Payload, &object); err != nil {
					t.Fatalf("snapshot %d: %v", index, err)
				}
				gotKeys := make([]string, 0, len(object))
				for key := range object {
					if !slices.Contains(wantKeys, key) {
						t.Errorf("snapshot %d publishes %q, which the daemon does not accept", index, key)
					}
					gotKeys = append(gotKeys, key)
				}
				for _, key := range wantKeys {
					if slices.Contains(gotKeys, key) || luaOptionalKeys[key] {
						continue
					}
					t.Errorf("snapshot %d omits %q, which this plugin must publish", index, key)
				}
			}
		})
	}
}

// TestPluginPublishesTheAlbumArt is the wire test for the field the daemon
// reads instead of opening state.get. The accessor supplies it when the event
// omits the key, and the event wins when it carries one, which is the same
// precedence buildSnapshot uses.
func TestPluginPublishesTheAlbumArt(t *testing.T) {
	tests := []struct {
		scenario string
		want     string
	}{
		{"playing", "https://i.scdn.co/image/x"},
		{"event-art", "https://i.scdn.co/image/event"},
	}
	for _, test := range tests {
		t.Run(test.scenario, func(t *testing.T) {
			run := runScenario(t, test.scenario)
			if len(run.Published) != 1 {
				t.Fatalf("published %d snapshots, want exactly 1", len(run.Published))
			}
			var state playback.State
			if err := json.Unmarshal(run.Published[0].Payload, &state); err != nil {
				t.Fatalf("decoding the snapshot: %v", err)
			}
			if state.AlbumArtURL != test.want {
				t.Errorf("album_art_url = %q; want %q", state.AlbumArtURL, test.want)
			}
		})
	}
}

// TestPluginWithholdsSnapshotWithoutStatus is the regression test for the
// status-less snapshot. A payload with no status is rejected by the daemon, and
// because the publish is retained it replaces the last good snapshot while
// doing so. The plugin must not send one at all.
func TestPluginWithholdsSnapshotWithoutStatus(t *testing.T) {
	for _, scenario := range []string{"state-nil", "all-nil"} {
		t.Run(scenario, func(t *testing.T) {
			run := runScenario(t, scenario)
			if len(run.Published) != 0 {
				t.Errorf("published %d snapshot(s) while the player state was unknown, want none",
					len(run.Published))
			}
			if len(run.Logs) == 0 {
				t.Error("withheld a snapshot without logging anything, so the gap stays invisible")
			}
		})
	}
}
