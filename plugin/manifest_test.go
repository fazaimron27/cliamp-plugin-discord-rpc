package main

// This file checks plugin.json and setup.json against the guest's behavior: one
// release version, exactly the events, commands, keys, permissions, and fields
// the handler uses.

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/diagnostics"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/discord"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
)

// fakeDiagnosticsHost is the smallest host the manifest command check needs:
// a live playing state and no stored record.
type fakeDiagnosticsHost struct{}

// Now returns a fixed host clock.
func (fakeDiagnosticsHost) Now() (int64, error) { return 0, nil }

// Status returns a playing player.
func (fakeDiagnosticsHost) Status() (string, error) { return "playing", nil }

// Playback returns a publishable playing state.
func (fakeDiagnosticsHost) Playback() (playback.State, bool, error) {
	return playback.State{Status: "playing"}, true, nil
}

// Load returns an empty record.
func (fakeDiagnosticsHost) Load() (diagnostics.Record, error) { return diagnostics.Record{}, nil }

// Save drops the record.
func (fakeDiagnosticsHost) Save(diagnostics.Record) error { return nil }

// The manifest and the source must report one release, subscribe to exactly
// the events the handler answers, declare exactly the commands and keys the
// handler reads, request only the permissions those need, and declare the
// settings form the user edits. The IPC patterns come from the Discord
// endpoint list, so the manifest cannot grant less or more than the client can
// reach, and `http` covers the optional catalog requests.
func TestManifestMatchesTheGuest(t *testing.T) {
	data, err := os.ReadFile("plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		ABI         int               `json:"abi"`
		ID          string            `json:"id"`
		Version     string            `json:"version"`
		Events      []string          `json:"events"`
		Commands    []string          `json:"commands"`
		Permissions []string          `json:"permissions"`
		Keys        map[string]string `json:"keys"`
		Fields      []struct {
			Key    string `json:"key"`
			Label  string `json:"label"`
			Secret bool   `json:"secret"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.ABI != 1 {
		t.Errorf("manifest ABI = %d, want 1", manifest.ABI)
	}
	if manifest.ID != "discord-rpc" {
		t.Errorf("manifest ID = %q, want discord-rpc", manifest.ID)
	}
	if manifest.Version != pluginVersion {
		t.Errorf("manifest version = %q, want %q", manifest.Version, pluginVersion)
	}
	required := []string{"app.start", "track.change", "playback.state", "player.seek", "app.quit"}
	subscribed := make(map[string]bool, len(manifest.Events))
	for _, event := range manifest.Events {
		subscribed[event] = true
	}
	for _, event := range required {
		if !subscribed[event] {
			t.Errorf("manifest does not subscribe to %q", event)
		}
	}
	if len(manifest.Events) != len(required) {
		t.Errorf("manifest subscribes to %v, want exactly %v", manifest.Events, required)
	}
	wantPermissions := append([]string{"http", "keymap", "ui"}, discord.PermissionPatterns()...)
	sort.Strings(wantPermissions)
	permissions := append([]string(nil), manifest.Permissions...)
	sort.Strings(permissions)
	if !reflect.DeepEqual(permissions, wantPermissions) {
		t.Errorf("manifest permissions = %v, want %v", manifest.Permissions, wantPermissions)
	}
	wantKeys := map[string]bool{toggleKey: true, screenKey: true}
	if len(manifest.Keys) != len(wantKeys) {
		t.Errorf("manifest keys = %v, want exactly %v", manifest.Keys, wantKeys)
	}
	for key, description := range manifest.Keys {
		if !wantKeys[key] {
			t.Errorf("manifest binds %q, which the handler does not read", key)
		}
		if strings.TrimSpace(description) == "" {
			t.Errorf("key %q has no description", key)
		}
	}

	wantCommands := []string{"check", "status"}
	commands := append([]string(nil), manifest.Commands...)
	sort.Strings(commands)
	if !reflect.DeepEqual(commands, wantCommands) {
		t.Fatalf("manifest commands = %v, want %v", manifest.Commands, wantCommands)
	}
	service := diagnostics.New(pluginVersion, fakeDiagnosticsHost{})
	for _, name := range manifest.Commands {
		if _, handled, err := service.Command("command." + name); !handled || err != nil {
			t.Errorf("manifest declares %q, but the handler does not answer it", name)
		}
	}

	wantFields := []string{"app_id", "lastfm_api_key", "large_image", "large_text", "cta_label", "cta_url"}
	if len(manifest.Fields) != len(wantFields) {
		t.Fatalf("manifest fields = %+v, want exactly %v", manifest.Fields, wantFields)
	}
	for index, field := range manifest.Fields {
		if field.Key != wantFields[index] {
			t.Errorf("field %d = %q, want %q", index, field.Key, wantFields[index])
		}
		if field.Label == "" {
			t.Errorf("field %q has no label", field.Key)
		}
		if field.Secret {
			t.Errorf("field %q is secret, but the plugin reads plain fields from Cliamp", field.Key)
		}
	}

	setupData, err := os.ReadFile("setup.json")
	if err != nil {
		t.Fatal(err)
	}
	var setup struct {
		Fields map[string]struct {
			Help   string `json:"help"`
			Secret *bool  `json:"secret"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(setupData, &setup); err != nil {
		t.Fatal(err)
	}
	if len(setup.Fields) != len(wantFields) {
		t.Errorf("setup fields = %v, want one help entry per manifest field", setup.Fields)
	}
	for _, key := range wantFields {
		entry, ok := setup.Fields[key]
		if !ok {
			t.Errorf("setup has no help for %q", key)
			continue
		}
		if strings.TrimSpace(entry.Help) == "" {
			t.Errorf("setup help for %q is empty", key)
		}
		if entry.Secret != nil && *entry.Secret {
			t.Errorf("setup marks %q secret, but the plugin reads plain fields from Cliamp", key)
		}
	}
}
