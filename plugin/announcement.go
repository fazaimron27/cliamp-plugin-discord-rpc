package main

// This file holds the status-line announcement rules. They are pure, so a
// native test can hold the wording and the duration that the wasip1 handler
// cannot be tested for directly.

import "github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"

// announcementSecs is how long Cliamp keeps the line on screen. Cliamp clamps
// ui.message at 60 seconds, so 20 is honored, and it is long enough to read
// after switching windows. The presence toggle shares the constant, so both
// pieces of feedback linger equally.
const announcementSecs = 20

// announcement is the line Cliamp shows after a publish, or "" when the
// state is not worth naming. Only a card with a track on it is worth naming,
// so a stopped state says nothing.
func announcement(state playback.State) string {
	if state.Status != "playing" && state.Status != "paused" {
		return ""
	}
	name := state.TrackName()
	if name == "" {
		return ""
	}
	return "Broadcasting to Discord: " + name
}
