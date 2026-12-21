package main

// This file wires the ABI handler to Cliamp's host: it dispatches events,
// commands, keys, and timers to the plugin engine and adapts the host
// services the plugin reads and writes.

import (
	"encoding/json"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
	cliamp "github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/sdk"
)

// lastAnnounced suppresses an immediate repeat of the same line, which a
// dragged progress bar would otherwise produce once per seek step.
var lastAnnounced string

// presenceWarnings keeps a broken presence store to one log line per distinct
// failure, since playback.state arrives every second.
var presenceWarnings presenceWarner

func main() {}

func init() { cliamp.Handle = handle }

// handle dispatches one event or command. An unknown method is ignored rather
// than reported, because the host only sends the events in the manifest.
func handle(method string, params json.RawMessage) (any, error) {
	if result, ok, err := command(method, hostDiagnostics{}); ok {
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
	hidden, err := togglePresence(hostPresence{})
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
	view := readDiagnostics(hostDiagnostics{})
	hidden, err := hostPresence{}.Hidden()
	if err != nil {
		return logError("discord-rpc: read presence: " + err.Error())
	}
	return cliamp.Call("ui.screen", map[string]any{
		"title":   "Discord RPC",
		"token":   "diagnostics",
		"columns": []string{"Field", "Value"},
		"rows":    diagnosticsScreenRows(view, hidden),
	}, nil)
}

// recordPublish writes one attempt to the diagnostic store. A store failure is
// logged and dropped, because it must not replace the publish outcome the
// attempt already has.
func recordPublish(state playback.State, haveState bool, publishErr error) {
	if err := recordPublishAttempt(hostDiagnostics{}, state, haveState, publishErr); err != nil {
		_ = logError("discord-rpc: write diagnostics: " + err.Error())
	}
}

// announce names the track in Cliamp's status line, unless the same line is
// already showing.
func announce(state playback.State) {
	text := announcement(state)
	if text == "" || text == lastAnnounced {
		return
	}
	lastAnnounced = text
	_ = cliamp.Call("ui.message", map[string]any{
		"text":    text,
		"seconds": announcementSecs,
	}, nil)
}

// logError writes one error line to the plugin log and returns the logging
// failure, if any, so a broken log does not disappear.
func logError(message string) error {
	return cliamp.Call("log", map[string]string{
		"level":   "error",
		"message": message,
	}, nil)
}

// hostSource reads the player and track once per snapshot and shares the
// answer among the fields that fall back to it.
type hostSource struct {
	player *playerState
	track  *trackState
}

// Player returns the live player state, reading it on first use.
func (s *hostSource) Player() (playerState, error) {
	if s.player != nil {
		return *s.player, nil
	}
	var value playerState
	if err := cliamp.Call("player.get", nil, &value); err != nil {
		return playerState{}, err
	}
	s.player = &value
	return value, nil
}

// Track returns the live track, reading it on first use.
func (s *hostSource) Track() (trackState, error) {
	if s.track != nil {
		return *s.track, nil
	}
	var value trackState
	if err := cliamp.Call("track.get", nil, &value); err != nil {
		return trackState{}, err
	}
	s.track = &value
	return value, nil
}

// hostDiagnostics is the diagnosticsHost the running plugin uses. Every call
// is a host service, so the record survives a reload and the commands read the
// same configuration the engine does.
type hostDiagnostics struct{}

// Now returns the host clock in Unix milliseconds.
func (hostDiagnostics) Now() (int64, error) {
	var ms int64
	err := cliamp.Call("time", nil, &ms)
	return ms, err
}

// Status returns the player status without building playback state, so a
// withheld publish can still record what the player was doing.
func (hostDiagnostics) Status() (string, error) {
	var player playerState
	if err := cliamp.Call("player.get", nil, &player); err != nil {
		return "", err
	}
	return player.Status, nil
}

// Snapshot builds the playback state an event-less command reading would use,
// which is what makes the publishable line current rather than historical.
func (hostDiagnostics) Snapshot() (playback.State, bool, error) {
	return buildSnapshot(playbackEvent{}, &hostSource{})
}

// Load reads the durable record. A missing key arrives as a JSON null, which
// leaves the zero record in place.
func (hostDiagnostics) Load() (diagnosticRecord, error) {
	var record diagnosticRecord
	if err := cliamp.Call("store.get", map[string]string{"key": diagnosticsKey}, &record); err != nil {
		return diagnosticRecord{}, err
	}
	return record, nil
}

// Save replaces the durable record.
func (hostDiagnostics) Save(record diagnosticRecord) error {
	return cliamp.Call("store.set", map[string]any{
		"key":   diagnosticsKey,
		"value": record,
	}, nil)
}

// hostPresence is the presenceHost the running plugin uses: the stored flag
// plus the two engine actions the key can request.
type hostPresence struct{}

// Hidden reads the stored flag. A missing key arrives as JSON null and leaves
// the flag false, which is the visible default.
func (hostPresence) Hidden() (bool, error) {
	var hidden bool
	err := cliamp.Call("store.get", map[string]string{"key": presenceKey}, &hidden)
	return hidden, err
}

// SetHidden replaces the stored flag.
func (hostPresence) SetHidden(hidden bool) error {
	return cliamp.Call("store.set", map[string]any{
		"key":   presenceKey,
		"value": hidden,
	}, nil)
}

// PublishLive publishes the state an ordinary event would send now.
func (hostPresence) PublishLive() error {
	return handleShowPresence()
}

// PublishStopped clears the card through the engine.
func (hostPresence) PublishStopped() error {
	return handleHidePresence()
}
