// Package provider is the closed allowlist of the sources Cliamp plays and the
// public URLs and artwork hosts those sources may publish.
//
// It is pure policy: standard library only, with no network, cache, clock, or
// host dependency. Every value it receives comes from a provider or a player,
// so resolution is refusal-first: a source not in the registry is published
// nowhere. This is the plugin's publication policy, not Cliamp's Wasm provider
// interface.
package provider

// This file holds the public surface: the shared publishable-URL rule, the
// read model Resolve returns, the registry lookup, and the artwork-host gate.
// Each linkable provider owns its rules in its own file; registry.go holds the
// explicit resolution order and inventory.go holds the refused sources.

import (
	"net/url"
	"strings"
)

// ID names one source in the closed registry.
type ID string

const (
	Spotify        ID = "spotify"
	Tidal          ID = "tidal"
	YandexMusic    ID = "yandex_music"
	Qobuz          ID = "qobuz"
	YouTube        ID = "youtube"
	YouTubeMusic   ID = "youtube_music"
	NetEase        ID = "netease"
	SoundCloud     ID = "soundcloud"
	Mixcloud       ID = "mixcloud"
	IBroadcast     ID = "ibroadcast"
	Telegram       ID = "telegram"
	Bandcamp       ID = "bandcamp"
	Bilibili       ID = "bilibili"
	Plex           ID = "plex"
	Jellyfin       ID = "jellyfin"
	Emby           ID = "emby"
	Navidrome      ID = "navidrome"
	Lyrion         ID = "lyrion"
	Audiobookshelf ID = "audiobookshelf"
	LocalFiles     ID = "local_files"
	M3UAndPLS      ID = "m3u_and_pls"
	SSH            ID = "ssh"
	InternetRadio  ID = "internet_radio"
	CliampRadio    ID = "cliamp_radio"
	Podcasts       ID = "podcasts"
	Xiaoyuzhou     ID = "xiaoyuzhou"
)

// Category groups the sources the way Cliamp's sources page does.
type Category string

const (
	CategoryStreaming  Category = "Streaming"
	CategorySelfHosted Category = "Self-hosted"
	CategoryLocal      Category = "Local"
	CategoryRadio      Category = "Radio"
	CategoryPodcasts   Category = "Podcasts"
)

// Status says whether a source can publish a public link and, when it cannot,
// why the registry inventory still names it.
type Status string

const (
	StatusLinkable     Status = "linkable"
	StatusCandidate    Status = "candidate"
	StatusPrivate      Status = "private"
	StatusLocal        Status = "local"
	StatusStream       Status = "stream"
	StatusContainer    Status = "container"
	StatusLostIdentity Status = "lost-identity"
)

// PublishableHTTPS parses raw and reports whether it is a URL the plugin may
// put on the card: HTTPS, and carrying no credential in its authority. The
// parsed URL comes back with the answer so a caller needing more of it does
// not parse twice.
//
// This is the one rule the publishing sites share, and it lives here because
// this package is where a value that must not be published is refused. It is
// applied to the value rather than to what survives of it: the URL rebuild and
// page pass-through mechanisms consult it before they look at anything else,
// and so do the artwork hosts and catalog sources. Leaving a rebuild site to
// drop the credential by construction would make the guarantee a property of
// that rebuild instead of a property of the rule — true today, and silently
// untrue the moment a mechanism republishes a value it was handed.
//
// A caller that needs more says so where the extra requirement is visible:
// Last.fm's pages must also name a host, and the player's artwork must also
// sit on the cover-host allowlist.
func PublishableHTTPS(raw string) (*url.URL, bool) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil {
		return nil, false
	}
	return parsed, true
}

// Link is a provider track's public identity: where it lives, and what to call
// the provider when the destination is named on the card.
type Link struct {
	Provider string
	URL      string
}

// Target is what one playback path yields to the card: its provider page, if
// any, and any thumbnail derived from the same validated identity.
type Target struct {
	Link         Link
	HasLink      bool
	Thumbnail    string
	HasThumbnail bool
}

// Resolve validates path once and reports both its provider page and its
// derived thumbnail. A caller needing both saves the second parse that calling
// Find and Artwork separately would cost.
//
// Entries are walked in registry order. A matched entry either accepts with a
// complete target or refuses the whole path; a matched-but-invalid identity
// never falls through to a later, looser entry.
func Resolve(path string) Target {
	path = strings.TrimSpace(path)
	if path == "" {
		return Target{}
	}
	for _, definition := range definitions {
		if definition.match == nil {
			continue
		}
		target, outcome := definition.match(path)
		switch outcome {
		case refused:
			return Target{}
		case accepted:
			target.Link.Provider = definition.Name
			return target
		}
	}
	return Target{}
}

// Find reports the provider that owns path and the exact public URL for the
// track. ok is false for every path that must not be published: a local
// filesystem path, a radio stream, a self-hosted stream URL carrying a
// credential, and any provider not in the linkable registry.
func Find(path string) (Link, bool) {
	target := Resolve(path)
	return target.Link, target.HasLink
}

// Artwork returns the public thumbnail derived from a video path, and false
// for every path this package will not link.
//
// It is the cheapest tier of the artwork ladder and the only one that costs
// nothing: a construction from the identity the matcher already validated,
// with no network, no cache and no host allowlist to keep. The variant is
// chosen for always existing — see youtubeThumbnail.
func Artwork(path string) (string, bool) {
	target := Resolve(path)
	return target.Thumbnail, target.HasThumbnail
}

// ArtistSearch returns the provider's artist search page for name. It is the
// keyless tier of the artist link: no id exists to build an exact artist page
// from, so the name is searched for instead. A provider with no route, and an
// empty name, both report false.
func (l Link) ArtistSearch(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", false
	}
	for _, definition := range definitions {
		if definition.Name != l.Provider {
			continue
		}
		if definition.ArtistSearch == nil {
			return "", false
		}
		return definition.ArtistSearch(name), true
	}
	return "", false
}

// CoverURL returns raw only when it is a URL the plugin may publish and it
// names a host on a provider's cover-host allowlist. Every candidate image
// goes through it, so the image is held to one rule.
//
// The host test is exact equality after folding case, and nothing beyond
// trimming whitespace is normalized. A suffix test would accept
// i.scdn.co.evil.example, and dropping a leading www. or m. the way
// normaliseHost does — which is right for the hosts a person may spell by hand
// — would accept m.i.scdn.co as i.scdn.co. Derived thumbnails such as
// i.ytimg.com are deliberately absent: they are constructed by the provider
// matcher for a validated identity, not accepted from playback state or a
// catalog response.
func CoverURL(raw string) string {
	raw = strings.TrimSpace(raw)
	parsed, ok := PublishableHTTPS(raw)
	if !ok {
		return ""
	}
	host := strings.ToLower(parsed.Hostname())
	for _, definition := range definitions {
		for _, allowed := range definition.CoverHosts {
			if host == allowed {
				return raw
			}
		}
	}
	return ""
}
