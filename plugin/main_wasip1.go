package main

// This file is the plugin's WASI entry point: it registers the ABI handler,
// dispatches Cliamp events and commands, and maps the plugin's key bindings to
// their commands.

import (
	"encoding/json"

	cliamp "github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/sdk"
)

func main() {}

func init() { cliamp.Handle = handle }

// handle dispatches one event or command. An unknown method is ignored rather
// than reported, because the host only sends the events in the manifest.
func handle(method string, params json.RawMessage) (any, error) {
	if result, ok, err := diagnosticsService.Command(method); ok {
		return result, err
	}
	switch method {
	case "app.start", "track.change", "playback.state", "player.seek":
		return nil, handlePlaybackEvent(params)
	case "app.quit":
		return nil, handleAppQuit()
	case "timer":
		return nil, handleEngineTimer(params)
	case "key":
		return nil, handleKey(params)
	}
	return nil, nil
}

// handleKey runs the key bindings the manifest declares. A key that is not
// ours is ignored rather than reported, because Cliamp sends a key to every
// plugin that binds it.
func handleKey(params json.RawMessage) error {
	var key struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(params, &key); err != nil {
		return logError("discord-rpc: read key: " + err.Error())
	}
	switch key.Key {
	case toggleKey:
		return togglePresenceCommand()
	case screenKey:
		return showDiagnosticsScreen()
	}
	return nil
}

// togglePresenceCommand flips the stored flag and names the result in Cliamp's
// status line, so the key press gives feedback even with no track playing.
func togglePresenceCommand() error {
	hidden, err := togglePresence(wasmPresenceHost{})
	if err != nil {
		return logError("discord-rpc: toggle presence: " + err.Error())
	}
	text := "Discord presence visible"
	if hidden {
		text = "Discord presence hidden"
	}
	_ = cliamp.Call("ui.message", map[string]any{
		"text":    text,
		"seconds": announcementSecs,
	}, nil)
	return nil
}

// showDiagnosticsScreen opens the panel the screen key binds. The rows come from
// one live reading plus the stored record, so the panel and the status command
// describe the same state.
func showDiagnosticsScreen() error {
	hidden, err := wasmPresenceHost{}.Hidden()
	if err != nil {
		return logError("discord-rpc: read presence: " + err.Error())
	}
	return cliamp.Call("ui.screen", map[string]any{
		"title":   "Discord RPC",
		"token":   "diagnostics",
		"columns": []string{"Field", "Value"},
		"rows":    diagnosticsService.ScreenRows(hidden),
	}, nil)
}
