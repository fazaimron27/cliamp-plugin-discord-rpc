package engine

// This file drives the incremental artwork lookup: starting it on a track
// change, stepping at most one provider request per callback, pacing
// MusicBrainz, and reporting catalog failures once per distinct error.

import (
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/artwork"
)

func (e *Engine) ensureArtwork(now time.Time) {
	if !e.visiblePlaying() {
		return
	}
	e.triedDiscord = true
	key := e.state.ArtworkKey()
	if key != e.artworkTrack {
		e.artworkTrack = key
		e.artworkInfo = artwork.TrackInfo{}
		e.artworkRetryAt = time.Time{}
		e.startLookup(now)
		return
	}
	if e.lookupActive || e.artworkInfo.Image != "" {
		return
	}
	if e.artworkRetryAt.IsZero() || !now.Before(e.artworkRetryAt) {
		e.startLookup(now)
	}
}

func (e *Engine) startLookup(now time.Time) {
	lookup, first := e.resolver.Begin(artworkRequest(e.state, e.target))
	e.lookup = lookup
	e.lookupActive = !first.Done
	if first.Report {
		e.artworkInfo = first.Info
		e.observeArtwork(first)
	}
	if first.Wait > 0 {
		e.lookupNext = now.Add(first.Wait)
	} else {
		e.lookupNext = now
	}
	if first.Done {
		e.lookup = nil
		e.lookupActive = false
		e.finishLookup(now)
	}
}

func (e *Engine) finishLookup(now time.Time) {
	if e.artworkInfo.Image == "" {
		e.artworkRetryAt = now.Add(e.refresh)
	} else {
		e.artworkRetryAt = time.Time{}
	}
}

func (e *Engine) stepLookup(now time.Time) {
	if !e.lookupActive || e.lookup == nil {
		return
	}
	result := e.lookup.Step()
	if result.Wait > 0 {
		e.lookupNext = now.Add(result.Wait)
		return
	}
	if result.Report {
		e.artworkInfo = result.Info
		e.observeArtwork(result)
	}
	if result.Done {
		e.lookup = nil
		e.lookupActive = false
		e.finishLookup(now)
		return
	}
	e.lookupNext = now.Add(minTimerDelay)
}

func (e *Engine) observeArtwork(result artwork.StepResult) {
	if result.Err != nil {
		if e.artworkFailure.first(result.Err.Error()) {
			e.host.Log("error", "resolve artwork: "+result.Err.Error())
		}
		return
	}
	if result.Info.TrackURL != "" || result.Info.ArtistURL != "" {
		e.artworkFailure.clear()
	}
}
