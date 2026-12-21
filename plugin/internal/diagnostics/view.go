package diagnostics

// This file holds the single live reading shared by commands and the screen:
// what the host answered, whether it makes the plugin publishable, and the
// human-readable fallbacks for missing values.

import (
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
)

// View is one reading of the host, shared by both commands so each host call
// happens once. A load or state failure is carried beside the value rather than
// aborting the report, because the report is what names the failure.
type View struct {
	record    Record
	recordErr error
	state     playback.State
	haveState bool
	stateErr  error
}

// read takes the one host reading both commands share.
func (s *Service) read() View {
	view := View{}
	view.record, view.recordErr = s.host.Load()
	view.state, view.haveState, view.stateErr = s.host.Playback()
	return view
}

// publishable reports whether the plugin would publish state right now, and
// why not when it would not.
func (v View) publishable() (bool, string) {
	if v.stateErr != nil {
		return false, "read player state: " + v.stateErr.Error()
	}
	if !v.haveState {
		return false, ErrNoPlayerState.Error()
	}
	return true, ""
}

// statusValue prefers the live status, falls back to the last one a publish
// recorded, and says so when neither exists.
func (v View) statusValue() string {
	if v.haveState && v.state.Status != "" {
		return v.state.Status
	}
	if v.record.Status != "" {
		return v.record.Status + " (last recorded)"
	}
	return "unknown"
}

// errorValue renders the last publish error, or the store failure that hides
// it.
func (v View) errorValue() string {
	if v.recordErr != nil {
		return "unavailable (" + v.recordErr.Error() + ")"
	}
	if v.record.LastError == "" {
		return "none"
	}
	return v.record.LastError
}
