package provider

// This file owns everything Spotify-specific: the opaque track and episode
// URI prefixes, its identifier shape, the public pages they translate to, its
// artist search route, and the cover host its playback state may carry.

import "net/url"

const (
	spotifyName          = "Spotify"
	spotifyTrackPrefix   = "spotify:track:"
	spotifyEpisodePrefix = "spotify:episode:"
)

var spotifyDefinition = Definition{
	ID:           Spotify,
	Name:         spotifyName,
	Category:     CategoryStreaming,
	Status:       StatusLinkable,
	CoverHosts:   []string{"i.scdn.co"},
	ArtistSearch: spotifyArtistSearch,
	match: matchURIs(
		uriTranslation{
			prefix:  spotifyTrackPrefix,
			page:    "https://open.spotify.com/track/%s",
			validID: isSpotifyID,
		},
		uriTranslation{
			prefix:  spotifyEpisodePrefix,
			page:    "https://open.spotify.com/episode/%s",
			validID: isSpotifyID,
		},
	),
}

// spotifyArtistSearch builds Spotify's public search page for name.
func spotifyArtistSearch(name string) string {
	return "https://open.spotify.com/search/" + url.PathEscape(name)
}

// isSpotifyID reports whether id is a bare Spotify identifier. Spotify ids are
// base62, so anything outside that charset is refused rather than escaped: a
// value that needs escaping was never an id.
func isSpotifyID(id string) bool {
	if id == "" {
		return false
	}
	for _, character := range id {
		if !isASCIIAlphanumeric(character) {
			return false
		}
	}
	return true
}
