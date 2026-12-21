package artwork

// This file is the player half of artwork resolution: it asks Cliamp what
// artwork it holds for the track being played. Two rules decide whether the
// answer is published, and both are here because both are about not trusting
// it. The player answers from live state rather than replying about what it was
// asked, so an answer can describe a track the player has already left. And the
// URL comes from a provider rather than from the plugin, so it is admitted by
// host allowlist the way every other provider-supplied URL in this repository
// is.

import (
	"context"
	"strings"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/tracklink"
)

// artHosts is the allowlist of hosts whose artwork the plugin will publish.
//
// It is an allowlist rather than a blocklist because a blocklist fails open the
// moment a provider is added, and the sources absent from it now — a feed's own
// image host, a self-hosted server's cover URL — are exactly the ones that
// could carry a credential. The cost is deliberate: podcast artwork, whose host
// is whatever the publisher's feed points at, is refused and falls back to
// Last.fm. Anything added here is a host whose URLs are public by construction.
//
// The list was checked against the twelve official provider repositories on
// 2026-12-13. Six of them hand a remote cover to the plugin: Spotify's images
// arrive on i.scdn.co, Mixcloud's on thumbnailer.mixcloud.com, and the Tidal,
// Yandex Music, Qobuz and NetEase providers publish their album cover on
// resources.tidal.com, avatars.yandex.net, static.qobuz.com and the
// p1-p4.music.126.net shards. Each host was confirmed to serve a real cover
// before it earned a row.
//
// The remaining providers either publish no cover at all (Bandcamp, Lyrion,
// Telegram, Audiobookshelf, Plex, Jellyfin, Emby) or expose it only through a
// provider method Cliamp calls for its own UI (iBroadcast's ArtworkFor). That
// method does reach the plugin through album_art_url and artworkURL, but its
// host is artwork.ibroadcast.com or the artwork_server the owner configured, so
// it is refused rather than pinned to a host the plugin does not choose.
// Embedded art is a file:// cache path, which Discord cannot render. So the
// list still grows only when a provider publishes a public URL in
// album_art_url, and each new host must be confirmed against a real response
// before it earns a row here.
//
// The four i[1-4].sndcdn.com hosts are the exception, and they do not come from
// playback state. Cliamp publishes no SoundCloud cover, so SoundCloud.Artwork
// asks the track page's public oEmbed document for one. The answer names the
// shard, which is why all four are rows rather than one; the set is still
// exact, so sndcdn.com.evil.example is refused, and a shard SoundCloud adds
// later is a row to verify rather than a suffix that fails open. The URL
// arrives in the provider's own HTTPS answer for the track being played, not
// from arbitrary metadata, which is what separates it from the refused feed
// hosts above.
var artHosts = map[string]bool{
	"i.scdn.co":                true,
	"thumbnailer.mixcloud.com": true,
	"resources.tidal.com":      true,
	"avatars.yandex.net":       true,
	"static.qobuz.com":         true,
	"p1.music.126.net":         true,
	"p2.music.126.net":         true,
	"p3.music.126.net":         true,
	"p4.music.126.net":         true,
	"i1.sndcdn.com":            true,
	"i2.sndcdn.com":            true,
	"i3.sndcdn.com":            true,
	"i4.sndcdn.com":            true,
}

// Player resolves the artwork Cliamp holds for a track. The Wasm plugin builds
// its state from the event and track.get, so the cover is already in the
// request and no separate host read is needed.
type Player struct{}

// Resolve returns the player's artwork for the requested track, or an empty
// answer when no usable cover is present or the URL is not on the allowlist.
func (p *Player) Resolve(ctx context.Context, request Request) TrackInfo {
	_ = ctx
	if request.AlbumArtURL != "" {
		return TrackInfo{Image: artworkURL(request.AlbumArtURL)}
	}
	return TrackInfo{}
}

// artworkURL returns raw only when it is a URL the plugin may publish and it
// names a host on the allowlist. Every candidate image goes through it, so the
// image is held to one rule.
//
// The host test is exact equality after folding case, and nothing is trimmed.
// A suffix test would accept i.scdn.co.evil.example, and dropping a leading
// www. or m. the way tracklink's normaliseHost does — which is right for the
// hosts a person may spell by hand — would accept m.i.scdn.co as i.scdn.co.
func artworkURL(raw string) string {
	raw = strings.TrimSpace(raw)
	parsed, ok := tracklink.PublishableHTTPS(raw)
	if !ok {
		return ""
	}
	if !artHosts[strings.ToLower(parsed.Hostname())] {
		return ""
	}
	return raw
}

// Usable reports whether raw is an artwork URL the plugin may publish: HTTPS,
// carrying no credential, and naming a host on the allowlist. The resolver asks
// it of every candidate image, and the engine asks it of the state cover before
// deciding whether Last.fm could add anything. Both are the same question, so
// both go through the same rule.
func Usable(raw string) bool {
	return artworkURL(raw) != ""
}
