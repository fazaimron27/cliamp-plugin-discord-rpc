package main

// This file wires the engine into the ABI handler: one lazy engine instance,
// driven by playback events, the presence toggle, timer callbacks, and app
// quit. The engine owns Discord IPC and every activity update; Cliamp carries
// the raw bytes and schedules the next step through its timer service.

import (
	"encoding/json"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/diagnostics"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/engine"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
	cliamp "github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/sdk"
)

// lastAnnounced suppresses an immediate repeat of the same line, which a
// dragged progress bar would otherwise produce once per seek step.
var lastAnnounced string

// presenceWarnings keeps a broken presence store to one log line per distinct
// failure, since playback.state arrives every second.
var presenceWarnings presenceWarner

var presenceEngine *engine.Engine

// diagnosticsService records publish outcomes and renders the status and check
// commands from one live reading plus that record.
var diagnosticsService = diagnostics.New(pluginVersion, wasmDiagnosticsHost{})

func newEngine() *engine.Engine {
	return engine.New(loadEngineConfig(), wasmHost{}, engine.Callbacks{
		OnPublish: recordEnginePublish,
	}, time.Now)
}

func handlePlaybackEvent(params json.RawMessage) error {
	hidden, hiddenErr := wasmPresenceHost{}.Hidden()
	if presenceWarnings.note(hiddenErr) {
		_ = logError("discord-rpc: read presence flag: " + hiddenErr.Error())
	}
	if hiddenErr == nil && hidden {
		if presenceEngine != nil {
			presenceEngine.SetHidden(true, time.Now())
		}
		return nil
	}
	state, ok, err := stateForEvent(params, &wasmSource{})
	if err != nil {
		recordPublish(playback.State{}, false, err)
		return logError("discord-rpc: " + err.Error())
	}
	if !ok {
		recordPublish(playback.State{}, false, diagnostics.ErrNoPlayerState)
		return logError("discord-rpc: no player state available, skipping publish")
	}
	if presenceEngine == nil {
		presenceEngine = newEngine()
	}
	presenceEngine.UpdateState(state, false, time.Now())
	return nil
}

func handleHidePresence() error {
	if presenceEngine != nil {
		presenceEngine.SetHidden(true, time.Now())
	}
	return nil
}

func handleShowPresence() error {
	return handlePlaybackEvent(nil)
}

func handleAppQuit() error {
	if presenceEngine != nil {
		presenceEngine.Shutdown(time.Now())
	}
	return nil
}

func handleEngineTimer(params json.RawMessage) error {
	var input struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(params, &input); err != nil {
		return nil
	}
	if input.ID != engine.TimerID || presenceEngine == nil {
		return nil
	}
	presenceEngine.OnTimer(time.Now())
	return nil
}

func recordEnginePublish(result engine.PublishResult) {
	haveState := result.HaveState && result.State.Status != ""
	recordPublish(result.State, haveState, result.Err)
	if result.Err != nil || result.Clear {
		return
	}
	announce(result.State)
}

// recordPublish writes one attempt to the diagnostic store. A store failure is
// logged and dropped, because it must not replace the publish outcome the
// attempt already has.
func recordPublish(state playback.State, haveState bool, publishErr error) {
	if err := diagnosticsService.RecordPublish(state, haveState, publishErr); err != nil {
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
