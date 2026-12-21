package provider

// This file owns YouTube's URL rebuild rule and the shared video identity
// checks used by YouTube Music: host normalization, the video-id charset and
// length, the canonical watch URL, and the derived i.ytimg.com thumbnail. Its
// artist link is a provider search route because no video id identifies an
// artist.

import (
	"fmt"
	"net/url"
	"strings"
)

const (
	youtubeName   = "YouTube"
	youtubeHost   = "youtube.com"
	youtuBeHost   = "youtu.be"
	videoIDLength = 11

	// youtubeThumbnail is the one thumbnail host and variant this package
	// publishes. maxresdefault is the better image and 404s for any video with
	// no HD source, which would leave the card with no image at all rather than
	// falling through to the asset below it; hqdefault always exists but is a
	// 4:3 canvas with the frame letterboxed inside it. mqdefault is the one
	// that both always exists and is clean 16:9.
	youtubeThumbnail = "https://i.ytimg.com/vi/%s/mqdefault.jpg"
)

var youtubeDefinition = Definition{
	ID:           YouTube,
	Name:         youtubeName,
	Category:     CategoryStreaming,
	Status:       StatusLinkable,
	ArtistSearch: youtubeArtistSearch,
	match: matchVideo(
		"www."+youtubeHost,
		youtubeHost,
		youtuBeHost,
	),
}

// youtubeArtistSearch builds YouTube's public search page for name.
func youtubeArtistSearch(name string) string {
	return "https://www.youtube.com/results?search_query=" + url.QueryEscape(name)
}

// matchVideo rebuilds a video page onto canonicalHost after checking the host
// and validating the video id. The same validated id also constructs the
// derived thumbnail, so a video path cannot become linkable without becoming
// artwork-able in the same definition. YouTube Music shares this mechanism
// because it publishes the same watch URL and thumbnail host.
func matchVideo(canonicalHost string, hosts ...string) matcher {
	return func(path string) (Target, matchOutcome) {
		parsed, ok := PublishableHTTPS(path)
		if !ok {
			return Target{}, noMatch
		}
		host := normaliseHost(parsed.Hostname())
		if !containsString(hosts, host) {
			return Target{}, noMatch
		}
		id, ok := videoID(parsed, host)
		if !ok {
			return Target{}, refused
		}
		return Target{
			Link:         Link{URL: "https://" + canonicalHost + "/watch?v=" + id},
			HasLink:      true,
			Thumbnail:    fmt.Sprintf(youtubeThumbnail, id),
			HasThumbnail: true,
		}, accepted
	}
}

// videoID extracts the video identity: the v parameter for the youtube hosts,
// and the path for youtu.be, which carries the id in the path instead.
func videoID(parsed *url.URL, host string) (string, bool) {
	id := parsed.Query().Get("v")
	if host == youtuBeHost {
		id = parsed.Path
	}
	id = strings.Trim(id, "/")
	if !isVideoID(id) {
		return "", false
	}
	return id, true
}

// isVideoID reports whether id is a bare YouTube video identifier.
func isVideoID(id string) bool {
	if len(id) != videoIDLength {
		return false
	}
	for _, character := range id {
		if !isASCIIAlphanumeric(character) && character != '-' && character != '_' {
			return false
		}
	}
	return true
}
