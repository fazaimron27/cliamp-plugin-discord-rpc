package engine

// This file turns a playback snapshot into what the Discord card is built from:
// the key that decides whether the card is re-sent, the public links a snapshot
// resolves to, the artwork lookup it needs, and the anchor its progress
// timeline starts from. It is the guest counterpart of the daemon's publish
// rules.

import (
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/artwork"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/presence"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/tracklink"
)

// republishKey covers the snapshot's public identity, the resolved artwork,
// and the derived links.
func republishKey(state playback.State, info artwork.TrackInfo, links presence.Links) string {
	return state.PresenceKey() + "\x00" + info.Image + "\x00" + links.Key()
}

// linksFor gathers every public URL a snapshot resolves to: the pages the
// catalog reported, and the provider page the playback path identifies.
func linksFor(state playback.State, info artwork.TrackInfo) presence.Links {
	links := presence.Links{
		TrackURL:  info.TrackURL,
		ArtistURL: info.ArtistURL,
		Source:    info.Source,
	}
	link, ok := tracklink.Find(state.Path)
	if !ok {
		return links
	}
	links.Provider = link.Provider
	links.ProviderURL = link.URL
	if search, ok := link.ArtistSearch(state.Artist); ok {
		links.ArtistSearchURL = search
	}
	return links
}

// artworkRequest describes the lookup for a snapshot and decides whether the
// card is already covered.
func artworkRequest(state playback.State) artwork.Request {
	request := artwork.Request{
		Path:        state.Path,
		Artist:      state.Artist,
		Title:       state.Title,
		AlbumArtURL: state.AlbumArtURL,
	}
	link, ok := tracklink.Find(state.Path)
	if !ok {
		return request
	}
	if _, ok := link.ArtistSearch(state.Artist); !ok {
		return request
	}
	_, derived := tracklink.Artwork(state.Path)
	request.Covered = derived || artwork.Usable(state.AlbumArtURL)
	return request
}

type timelineTracker struct {
	last    playback.State
	have    bool
	nowUnix func() int64
}

// Accept stamps a snapshot with the time it was observed and decides where its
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
