package provider

// This file owns everything YouTube Music-specific: its host, canonical watch
// page, and artist search route. Video id validation and the derived
// i.ytimg.com thumbnail are shared with YouTube in youtube.go.

import "net/url"

const (
	youtubeMusicName = "YouTube Music"
	youtubeMusicHost = "music.youtube.com"
)

var youtubeMusicDefinition = Definition{
	ID:           YouTubeMusic,
	Name:         youtubeMusicName,
	Category:     CategoryStreaming,
	Status:       StatusLinkable,
	ArtistSearch: youtubeMusicArtistSearch,
	match: matchVideo(
		youtubeMusicHost,
		youtubeMusicHost,
	),
}

// youtubeMusicArtistSearch builds YouTube Music's public search page for name.
func youtubeMusicArtistSearch(name string) string {
	return "https://music.youtube.com/search?q=" + url.QueryEscape(name)
}
