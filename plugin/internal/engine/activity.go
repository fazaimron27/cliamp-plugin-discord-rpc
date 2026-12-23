package engine

// This file turns playback state into what the Discord card is built from: the
// key that decides whether the card is re-sent, the public links a state
// resolves to, and the artwork lookup it needs.

import (
	"strings"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/artwork"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/presence"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/provider"
)

// republishKey covers the state's public identity, the resolved artwork, and
// the derived links.
func republishKey(state playback.State, info artwork.TrackInfo, links presence.Links) string {
	return state.PresenceKey() + "\x00" + info.Image + "\x00" + links.Key()
}

// linksFor gathers every public URL a state resolves to: the pages the catalog
// reported, and the provider page the already-resolved target identifies.
func linksFor(state playback.State, target provider.Target, info artwork.TrackInfo) presence.Links {
	links := presence.Links{
		TrackURL:  info.TrackURL,
		ArtistURL: info.ArtistURL,
	}
	if !target.HasLink {
		return links
	}
	links.ProviderURL = target.Link.URL
	if search, ok := target.Link.ArtistSearch(state.Artist); ok {
		links.ArtistSearchURL = search
	}
	return links
}

// artworkRequest describes the lookup for a state and decides whether the card
// is already covered. The target was resolved once when the state arrived, so
// the provider page, thumbnail and artist-search availability all come from
// that reading rather than parsing the path again.
func artworkRequest(state playback.State, target provider.Target) artwork.Request {
	request := artwork.Request{
		Path:        state.Path,
		Artist:      state.Artist,
		Title:       state.Title,
		AlbumArtURL: state.AlbumArtURL,
		Target:      &target,
		// A live stream with no artist and no stream title carries only its
		// station label, which is not a track title. Asking the catalogs would
		// search for a recording that cannot exist and can only log failures
		// or attach unrelated pages.
		SkipCatalog: state.Stream && state.Live &&
			strings.TrimSpace(state.Artist) == "" && strings.TrimSpace(state.StreamTitle) == "",
	}
	if target.HasLink {
		request.Covered = target.HasThumbnail || artwork.Usable(state.AlbumArtURL)
	}
	return request
}
