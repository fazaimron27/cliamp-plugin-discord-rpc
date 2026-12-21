package engine

// This file holds the progress-timeline tracker: it stamps each state with its
// observation time and keeps or resets the timeline start as playback advances.

import (
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
)

type timelineTracker struct {
	last    playback.State
	have    bool
	nowUnix func() int64
}

// Accept stamps a state with the time it was observed and decides where its
// progress timeline starts.
func (t *timelineTracker) Accept(state playback.State) playback.State {
	observed := state.ObservedAt
	if observed <= 0 {
		if t.nowUnix != nil {
			observed = t.nowUnix()
		} else {
			observed = time.Now().Unix()
		}
	}
	state.ObservedAt = observed
	if state.IsPlaying() {
		keepTimeline := t.have && t.last.IsPlaying() && state.TrackKey() == t.last.TrackKey()
		if keepTimeline {
			expected := t.last.Position + max(observed-t.last.ObservedAt, 0)
			delta := state.Position - expected
			if delta < 0 {
				delta = -delta
			}
			keepTimeline = delta <= 2
		}
		if keepTimeline {
			state.StartedAt = t.last.StartedAt
		} else {
			state.StartedAt = observed - min(max(state.Position, 0), state.Duration)
		}
	}
	t.last = state
	t.have = true
	return state
}
