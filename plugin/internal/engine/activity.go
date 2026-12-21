package engine

// This file turns playback state into what the Discord card is built from: the
// key that decides whether the card is re-sent, the public links a state
// resolves to, and the artwork lookup it needs.

import (
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/artwork"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/presence"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/tracklink"
)

// republishKey covers the state's public identity, the resolved artwork, and
// the derived links.
func republishKey(state playback.State, info artwork.TrackInfo, links presence.Links) string {
	return state.PresenceKey() + "\x00" + info.Image + "\x00" + links.Key()
}

// linksFor gathers every public URL a state resolves to: the pages the catalog
// reported, and the provider page the playback path identifies.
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

// artworkRequest describes the lookup for a state and decides whether the card
// is already covered.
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
