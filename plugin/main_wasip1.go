package main

// This file wires the ABI handler to Cliamp's host: it reads the plugin
// config, turns each event into a snapshot, publishes it, and announces the
// track that was sent.

import (
	"encoding/json"
	"fmt"

	cliamp "github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/sdk"
)

// defaultTransport is the transport the daemon also assumes when config.toml
// names none. The WebAssembly plugin only implements it.
const defaultTransport = "ipc"

// announcementSecs matches the Last.fm plugin's message duration, so a track
// change and a scrobble linger for the same time.
const announcementSecs = 10

// lastAnnounced suppresses an immediate repeat of the same line, which a
// dragged progress bar would otherwise produce once per seek step.
var lastAnnounced string

func main() {}

func init() { cliamp.Handle = handle }

// handle dispatches one event or command. An unknown method is ignored rather
// than reported, because the host only sends the events in the manifest.
func handle(method string, params json.RawMessage) (any, error) {
	transport, err := pluginTransport()
	if err != nil {
		return nil, err
	}
	if transport != defaultTransport {
		return nil, logError(fmt.Sprintf(
			"discord-rpc: transport %q is not supported by the WebAssembly plugin; use %q",
			transport, defaultTransport,
		))
	}
	switch method {
	case "app.start", "track.change", "playback.state", "player.seek":
		return nil, publish(params, "")
	case "app.quit":
		return nil, publish(nil, "stopped")
	}
	return nil, nil
}

// pluginTransport reads the same config.toml key the daemon reads, so a value
// that would leave the halves on different transports is reported here too.
func pluginTransport() (string, error) {
	var config map[string]string
	if err := cliamp.Call("config", nil, &config); err != nil {
		return "", err
	}
	if config["transport"] == "" {
		return defaultTransport, nil
	}
	return config["transport"], nil
}

// publish builds and sends one retained snapshot, then announces the track it
// carried. A failed publish is logged and swallowed: the host has no useful
// reply for the event that caused it.
func publish(params json.RawMessage, forcedStatus string) error {
	event := playbackEvent{}
	if len(params) > 0 && string(params) != "null" {
		if err := json.Unmarshal(params, &event); err != nil {
			return logError("discord-rpc: read event: " + err.Error())
		}
	}
	snap, ok, err := buildSnapshot(event, forcedStatus, &hostSource{})
	if err != nil {
		return logError("discord-rpc: read player state: " + err.Error())
	}
	if !ok {
		return logError("discord-rpc: no player state available, skipping publish")
	}
	err = cliamp.Call("publish", map[string]any{
		"topic":   "playback",
		"payload": snap,
		"retain":  true,
	}, nil)
	if err != nil {
		return logError("discord-rpc: publish failed: " + err.Error())
	}
	announce(snap)
	return nil
}

// announce names the track in Cliamp's status line. Only a card with a track
// on it is worth naming, so a stopped snapshot says nothing.
func announce(snap snapshot) {
	if snap.Status != "playing" && snap.Status != "paused" {
		return
	}
	name := trackName(snap)
	if name == "" {
		return
	}
	text := "Broadcasting to Discord: " + name
	if text == lastAnnounced {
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
