package provider

// This file owns everything SoundCloud-specific: its page pass-through rules,
// reserved profile namespaces, artist search route, the i1-i4.sndcdn.com
// cover hosts accepted for oEmbed artwork, and the helper that exposes the
// validated track page to the provider artwork source under provider/artwork.

import "net/url"

const (
	soundcloudName = "SoundCloud"
	soundcloudHost = "soundcloud.com"
)

var soundcloudDefinition = Definition{
	ID:           SoundCloud,
	Name:         soundcloudName,
	Category:     CategoryStreaming,
	Status:       StatusLinkable,
	CoverHosts:   []string{"i1.sndcdn.com", "i2.sndcdn.com", "i3.sndcdn.com", "i4.sndcdn.com"},
	ArtistSearch: soundcloudArtistSearch,
	// SoundCloud publishes no cover in playback state: the i1-i4.sndcdn.com
	// hosts are accepted for the thumbnail_url in its public oEmbed
	// response, keyed by the same validated track page.
	match: matchPage(pageSpec{
		host:          soundcloudHost,
		canonicalHost: soundcloudHost,
		reservedFirst: []string{"stations"},
		reservedSecond: []string{
			"tracks", "albums", "sets", "reposts", "likes", "spotlight",
			"comments",
		},
	}),
}

// soundcloudArtistSearch builds SoundCloud's public search page for name.
func soundcloudArtistSearch(name string) string {
	return "https://soundcloud.com/search?q=" + url.QueryEscape(name)
}

// SoundCloudTrack reports the canonical SoundCloud track page for path. It is
// the same URL Find publishes, exposed because the provider artwork source has
// to ask SoundCloud about exactly the page the card links to. A path another provider
// owns, a SoundCloud profile or set, and a local file all report false rather
// than a URL that does not describe the track.
func SoundCloudTrack(path string) (string, bool) {
	link, ok := Find(path)
	if !ok {
		return "", false
	}
	return link.SoundCloudTrack()
}

// SoundCloudTrack reports the canonical SoundCloud page named by an already
// validated link, so a caller holding a Link does not have to parse its path
// again. Any other provider reports false.
func (l Link) SoundCloudTrack() (string, bool) {
	if l.Provider != soundcloudName {
		return "", false
	}
	return l.URL, true
}
