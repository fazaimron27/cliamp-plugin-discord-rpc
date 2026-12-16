//go:build wasip1

package main

// This file wires the daemonless engine into the ABI handler. The engine is
// preferred when the host exposes the ipc byte-stream capability; hosts without
// it fall back to publishing the retained snapshot for cliamp-rpcd.

import (
	"encoding/json"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/engine"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
)

const (
	modeUnknown = iota
	modeDaemonless
	modeDaemon
)

var (
	presenceMode   = modeUnknown
	presenceEngine *engine.Engine
)

func ensureEngineMode() int {
	if presenceMode != modeUnknown {
		return presenceMode
	}
	cfg := loadEngineConfig()
	eng := engine.New(cfg, wasmHost{}, engine.Callbacks{OnPublish: recordEnginePublish}, time.Now)
	supported, err := eng.CheckSupport()
	if !supported {
		presenceMode = modeDaemon
		if err != nil {
			wasmHost{}.Log("info", "discord-rpc: local IPC unavailable, using cliamp-rpcd: "+err.Error())
		}
		eng.Close()
		return presenceMode
	}
	presenceEngine = eng
	presenceMode = modeDaemonless
	return presenceMode
}

func handlePlaybackEvent(params json.RawMessage) error {
	hidden, hiddenErr := hostPresence{}.Hidden()
	if presenceWarnings.note(hiddenErr) {
		_ = logError("discord-rpc: read presence flag: " + hiddenErr.Error())
	}
	if hiddenErr == nil && hidden {
		if presenceMode == modeDaemonless && presenceEngine != nil {
			presenceEngine.SetHidden(true, time.Now())
		}
		return nil
	}
	if presenceMode == modeUnknown {
		ensureEngineMode()
	}
	if presenceMode == modeDaemon {
		return publish(params, "")
	}
	snap, ok, err := snapshotForEvent(params, "", &hostSource{})
	if err != nil {
		recordPublish(snapshot{}, false, err)
		return logError("discord-rpc: " + err.Error())
	}
	if !ok {
		recordPublish(snapshot{}, false, errNoPlayerState)
		return logError("discord-rpc: no player state available, skipping publish")
	}
	presenceEngine.UpdateState(stateFromSnapshot(snap), false, time.Now())
	if presenceEngine.Unsupported() {
		presenceEngine.Close()
		presenceEngine = nil
		presenceMode = modeDaemon
		wasmHost{}.Log("info", "discord-rpc: local IPC unavailable, using cliamp-rpcd")
		return publishSnapshot(snap)
	}
	return nil
}

func handleHidePresence() error {
	if presenceMode == modeUnknown {
		ensureEngineMode()
	}
	if presenceMode == modeDaemonless && presenceEngine != nil {
		presenceEngine.SetHidden(true, time.Now())
		if presenceEngine.Unsupported() {
			presenceEngine.Close()
			presenceEngine = nil
			presenceMode = modeDaemon
			return publish(nil, "stopped")
		}
		return nil
	}
	return publish(nil, "stopped")
}

func handleShowPresence() error {
	return handlePlaybackEvent(nil)
}

func handleAppQuit() error {
	if presenceMode == modeUnknown {
		ensureEngineMode()
	}
	if presenceMode == modeDaemonless && presenceEngine != nil {
		presenceEngine.Shutdown(time.Now())
		return nil
	}
	return publish(nil, "stopped")
}

func handleEngineTimer(params json.RawMessage) error {
	var input struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(params, &input); err != nil {
		return nil
	}
	if input.ID != engine.TimerID || presenceMode != modeDaemonless || presenceEngine == nil {
		return nil
	}
	presenceEngine.OnTimer(time.Now())
	if presenceEngine.Unsupported() {
		presenceEngine.Close()
		presenceEngine = nil
		presenceMode = modeDaemon
		wasmHost{}.Log("info", "discord-rpc: local IPC unavailable, using cliamp-rpcd")
		hidden, hiddenErr := hostPresence{}.Hidden()
		if hiddenErr == nil && hidden {
			return nil
		}
		return publish(nil, "")
	}
	return nil
}

func recordEnginePublish(result engine.PublishResult) {
	snap := snapshotFromState(result.State)
	haveSnap := result.HaveState && snap.Status != ""
	if result.Err != nil {
		recordPublish(snap, haveSnap, result.Err)
		return
	}
	recordPublish(snap, haveSnap, nil)
	if !result.Clear {
		announce(snap)
	}
}

func snapshotFromState(state playback.State) snapshot {
	return snapshot{
		Status:        state.Status,
		Title:         state.Title,
		Artist:        state.Artist,
		Album:         state.Album,
		Path:          state.Path,
		AlbumArtURL:   state.AlbumArtURL,
		StreamTitle:   state.StreamTitle,
		Live:          state.Live,
		Year:          state.Year,
		Duration:      state.Duration,
		Position:      state.Position,
		Stream:        state.Stream,
		PluginVersion: state.PluginVersion,
	}
}

func stateFromSnapshot(snap snapshot) playback.State {
	return playback.State{
		Status:        snap.Status,
		Title:         snap.Title,
		Artist:        snap.Artist,
		Album:         snap.Album,
		Path:          snap.Path,
		AlbumArtURL:   snap.AlbumArtURL,
		StreamTitle:   snap.StreamTitle,
		Live:          snap.Live,
		Year:          snap.Year,
		Duration:      snap.Duration,
		Position:      snap.Position,
		Stream:        snap.Stream,
		PluginVersion: snap.PluginVersion,
	}
}
