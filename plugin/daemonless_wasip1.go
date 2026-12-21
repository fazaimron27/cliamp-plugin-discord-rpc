//go:build wasip1

package main

// This file wires the engine into the ABI handler: one lazy engine instance,
// driven by playback events, the presence toggle, timer callbacks, and app
// quit. The engine owns Discord IPC and every activity update; Cliamp carries
// the raw bytes and schedules the next step through its timer service.

import (
	"encoding/json"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/engine"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
)

var presenceEngine *engine.Engine

func newEngine() *engine.Engine {
	return engine.New(loadEngineConfig(), wasmHost{}, engine.Callbacks{
		OnPublish: recordEnginePublish,
	}, time.Now)
}

func handlePlaybackEvent(params json.RawMessage) error {
	hidden, hiddenErr := hostPresence{}.Hidden()
	if presenceWarnings.note(hiddenErr) {
		_ = logError("discord-rpc: read presence flag: " + hiddenErr.Error())
	}
	if hiddenErr == nil && hidden {
		if presenceEngine != nil {
			presenceEngine.SetHidden(true, time.Now())
		}
		return nil
	}
	state, ok, err := snapshotForEvent(params, &hostSource{})
	if err != nil {
		recordPublish(playback.State{}, false, err)
		return logError("discord-rpc: " + err.Error())
	}
	if !ok {
		recordPublish(playback.State{}, false, errNoPlayerState)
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
