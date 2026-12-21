package provider

// This file tests the refusal first and the translation second. Most of what it
// asserts is that a path produces no link at all — every value a provider or a
// player has actually handed the plugin, including the five self-hosted
// providers whose stream URLs carry a live credential.

import (
	"strings"
	"testing"
)

// refusedPaths is the corpus every refusal guard in this package iterates. It
// is one list rather than one per entry point on purpose: the property worth
// holding is that a path Find refuses, Artwork refuses too, and that property
// is only total if both are driven by the same corpus.
var refusedPaths = []struct {
	name string
	path string
}{
	{"empty path", ""},
	{"whitespace only", "   "},
	{"local filesystem path", "/home/faza/Music/AC-DC/Back in Black.flac"},
	{"relative filesystem path", "Music/song.mp3"},
	{"navidrome stream carries a credential", "https://music.example.com/rest/stream?id=1&u=faza&t=deadbeef"},
	{"plex stream carries a token", "https://plex.example.com/library/parts/9/file.flac?X-Plex-Token=secret"},
	{"jellyfin stream carries an api key", "https://jf.example.com/media/Items/track-1/Download?api_key=new-token"},
	{"audiobookshelf stream carries a token", "https://abs.example.com/api/items/i1/file/1?token=auth"},
	{"radio stream has no stable identity", "https://stream.example.com/live.mp3"},
	{"tidal with no id", "tidal://track/"},
	{"tidal with a non-numeric id", "tidal://track/abc"},
	{"tidal album is not a track", "tidal://album/12345"},
	{"yandex with no id", "yandex:track:"},
	{"yandex with a non-numeric id", "yandex:track:abc"},
	{"yandex with an album suffix is refused", "yandex:track:123:456"},
	{"qobuz with no id", "qobuz://track/"},
	{"qobuz with a non-numeric id", "qobuz://track/abc"},
	{"qobuz with a query suffix", "qobuz://track/123?x=1"},
	{"qobuz with a path traversal", "qobuz://track/../../../evil"},
	{"tidal plugin track with no id", "plugin://tidal/"},
	{"tidal plugin track with a non-numeric id", "plugin://tidal/abc"},
	{"yandex plugin track with an album suffix", "plugin://yandex/123:456"},
	{"qobuz plugin track with a query suffix", "plugin://qobuz/123?x=1"},
	{"qobuz plugin track with a fragment", "plugin://qobuz/123#x"},
	{"qobuz plugin track with a path traversal", "plugin://qobuz/%2e%2e"},
	{"qobuz plugin track with an extra segment", "plugin://qobuz/123/456"},
	{"qobuz plugin track with an escaped id", "plugin://qobuz/%31%32%33"},
	{"plugin track with a lookalike plugin id", "plugin://tidal.evil/123"},
	{"plugin track with an uppercase plugin id", "plugin://Tidal/123"},
	{"plugin track with a credential in the authority", "plugin://user@tidal/123"},
	{"unlisted plugin id has no public page", "plugin://lyrion/12345"},
	{"lyrion is self-hosted", "lyrion://track/12345"},
	{"ibroadcast is a private library", "ibroadcast://track/12345"},
	{"telegram is chat-internal", "telegram:123456789:42"},
	{"plex is a private server", "plex:track:server-id:12345"},
	{"plex stream carries a token", "plex:track:server-id:12345?X-Plex-Token=secret"},
	{"plugin guest id has no public page", "plugin://guest/spotify%3Atrack%3Aabc"},
	{"netease with a non-numeric id", "https://music.163.com/#/song?id=abc"},
	{"netease with no id", "https://music.163.com/#/song"},
	{"netease album page is not a track", "https://music.163.com/#/album?id=12345"},
	{"netease dj radio is not a track", "https://music.163.com/#/djradio?id=12345"},
	{"netease path is not the song route", "https://music.163.com/album?id=12345"},
	{"netease over http is refused", "http://music.163.com/song?id=12345"},
	{"netease lookalike host", "https://music.163.com.evil.example/song?id=12345"},
	{"netease with a credential in the authority", "https://user:secret@music.163.com/#/song?id=12345"},
	{"soundcloud profile tab is not a track", "https://soundcloud.com/artist/tracks"},
	{"soundcloud set is not a track", "https://soundcloud.com/artist/sets/summer"},
	{"soundcloud stations namespace is refused", "https://soundcloud.com/stations/track"},
	{"soundcloud with one segment", "https://soundcloud.com/artist"},
	{"soundcloud with three segments", "https://soundcloud.com/artist/song/extra"},
	{"soundcloud with a path traversal", "https://soundcloud.com/../evil"},
	{"soundcloud with a percent-encoded segment", "https://soundcloud.com/artist/a%20b"},
	{"soundcloud with an encoded separator", "https://soundcloud.com/artist%2Fevil/song"},
	{"soundcloud with a credential in the authority", "https://user:secret@soundcloud.com/artist/song"},
	{"soundcloud over http is refused", "http://soundcloud.com/artist/song"},
	{"soundcloud lookalike host", "https://soundcloud.com.evil.example/artist/song"},
	{"mixcloud profile tab is not a track", "https://www.mixcloud.com/artist/stream"},
	{"mixcloud with one segment", "https://www.mixcloud.com/artist"},
	{"mixcloud with three segments", "https://www.mixcloud.com/artist/show/extra"},
	{"mixcloud beta host is not on the allowlist", "https://beta.mixcloud.com/artist/show"},
	{"mixcloud over http is refused", "http://www.mixcloud.com/artist/show"},
	{"bandcamp has no provider entry", "https://artist.bandcamp.com/track/song"},
	{"bilibili short link needs network resolution", "https://b23.tv/BV1ogUxz3Eoi"},
	{"bilibili search is not a video", "https://search.bilibili.com/all?keyword=test"},
	{"bilibili space host is not on the allowlist", "https://space.bilibili.com/12345/video/BV1ogUxz3Eoi"},
	{"bilibili over http is refused", "http://www.bilibili.com/video/BV1ogUxz3Eoi"},
	{"bilibili lookalike host", "https://www.bilibili.com.evil.example/video/BV1ogUxz3Eoi"},
	{"bilibili with a credential in the authority", "https://user:secret@www.bilibili.com/video/BV1ogUxz3Eoi"},
	{"bilibili with no video id", "https://www.bilibili.com/video/"},
	{"bilibili with a legacy av id", "https://www.bilibili.com/video/av117818754337238"},
	{"bilibili with a truncated BV id", "https://www.bilibili.com/video/BV1ogUxz3Eo"},
	{"bilibili with a long BV id", "https://www.bilibili.com/video/BV1ogUxz3Eoix"},
	{"bilibili with a zero in the BV id", "https://www.bilibili.com/video/BV1ogUxz3E0i"},
	{"bilibili with an uppercase O in the BV id", "https://www.bilibili.com/video/BV1ogUxz3EOi"},
	{"bilibili with an uppercase I in the BV id", "https://www.bilibili.com/video/BV1ogUxz3EIi"},
	{"bilibili with a lowercase l in the BV id", "https://www.bilibili.com/video/BV1ogUxz3Eli"},
	{"bilibili with an extra path segment", "https://www.bilibili.com/video/BV1ogUxz3Eoi/extra"},
	{"bilibili festival path is not a video", "https://www.bilibili.com/festival/x?bvid=BV1ogUxz3Eoi"},
	{"bilibili with a non-numeric part", "https://www.bilibili.com/video/BV1ogUxz3Eoi?p=abc"},
	{"bilibili with a zero part", "https://www.bilibili.com/video/BV1ogUxz3Eoi?p=0"},
	{"bilibili with a negative part", "https://www.bilibili.com/video/BV1ogUxz3Eoi?p=-1"},
	{"bilibili with duplicate parts", "https://www.bilibili.com/video/BV1ogUxz3Eoi?p=1&p=2"},
	{"bilibili with a malformed query", "https://www.bilibili.com/video/BV1ogUxz3Eoi?p=%zz"},
	{"spotify album is not a track", "spotify:album:1DFixLWuPkv3KT3TnV35m3"},
	{"spotify track with no id", "spotify:track:"},
	{"spotify track with a path traversal", "spotify:track:../../../evil"},
	{"spotify track with a query", "spotify:track:abc?x=1"},
	{"spotify track with a fragment", "spotify:track:abc#x"},
	{"youtube over http is refused", "http://www.youtube.com/watch?v=dQw4w9WgXcQ"},
	{"youtube with a javascript scheme", "javascript:alert(1)"},
	{"youtube lookalike host", "https://youtube.com.evil.example/watch?v=dQw4w9WgXcQ"},
	{"youtube with no video id", "https://www.youtube.com/watch"},
	{"youtube with a truncated video id", "https://www.youtube.com/watch?v=short"},
	{"youtube with a video id outside the charset", "https://www.youtube.com/watch?v=dQw4w9WgXc."},
	{"youtube with a credential in the authority", "https://user:secret@www.youtube.com/watch?v=dQw4w9WgXcQ"},
	{"youtube music over http is refused", "http://music.youtube.com/watch?v=dQw4w9WgXcQ"},
}

// TestFindRefusesEveryPathWeMustNotPublish is the guard that matters most. Each
// case is a value a provider or a player has actually handed the plugin, and
// every one of them must come back unlinked: a local filesystem path, a radio
// stream with no stable identity, and above all the self-hosted stream URLs,
// which carry a live credential in the path itself.
func TestFindRefusesEveryPathWeMustNotPublish(t *testing.T) {
	for _, testCase := range refusedPaths {
		t.Run(testCase.name, func(t *testing.T) {
			got, ok := Find(testCase.path)
			if ok {
				t.Fatalf("Find(%q) = %+v, ok=true; want ok=false", testCase.path, got)
			}
			if got.URL != "" {
				t.Fatalf("Find(%q) returned a URL %q alongside ok=false", testCase.path, got.URL)
			}
		})
	}
}

// TestArtworkRefusesEveryPathFindRefuses is the guard that keeps the two entry
// points from drifting apart. They share one parser, so a path that yields no
// link must yield no thumbnail: if this fails, a credential-bearing path or a
// local filename has found a second way onto the card.
func TestArtworkRefusesEveryPathFindRefuses(t *testing.T) {
	for _, testCase := range refusedPaths {
		t.Run(testCase.name, func(t *testing.T) {
			if got, ok := Artwork(testCase.path); ok {
				t.Errorf("Artwork(%q) = %q, ok=true; want ok=false", testCase.path, got)
			}
		})
	}
}

// TestArtworkDerivesAThumbnailOnlyForVideoPaths covers the derived tier: a
// video path yields the thumbnail for its own id, through the same host
// normalisation and the same narrowing Find applies.
func TestArtworkDerivesAThumbnailOnlyForVideoPaths(t *testing.T) {
	cases := []struct {
		name string
		path string
		want string
	}{
		{
			name: "youtube watch",
			path: "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
			want: "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg",
		},
		{
			name: "youtu.be short link",
			path: "https://youtu.be/dQw4w9WgXcQ",
			want: "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg",
		},
		{
			name: "youtube music shares the video id",
			path: "https://music.youtube.com/watch?v=dQw4w9WgXcQ",
			want: "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg",
		},
		{
			name: "a playlist and a timestamp do not reach the thumbnail",
			path: "https://www.youtube.com/watch?v=dQw4w9WgXcQ&list=PLabcdefg&index=4&t=42s",
			want: "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg",
		},
		{
			name: "mobile host is normalised",
			path: "https://m.youtube.com/watch?v=dQw4w9WgXcQ",
			want: "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg",
		},
		{
			name: "an uppercase host is normalised",
			path: "https://WWW.YouTube.COM/watch?v=dQw4w9WgXcQ",
			want: "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, ok := Artwork(testCase.path)
			if !ok {
				t.Fatalf("Artwork(%q) ok=false; want a thumbnail", testCase.path)
			}
			if got != testCase.want {
				t.Fatalf("Artwork(%q) = %q; want %q", testCase.path, got, testCase.want)
			}
		})
	}
}

// TestFindNeverPublishesACredentialSubstring is the second half of the guard:
// refusal is not enough on its own, because a future change could start
// returning a URL it derived from a credential-bearing path. The tokens below
// are the markers each self-hosted server puts in its stream URL.
func TestFindNeverPublishesACredentialSubstring(t *testing.T) {
	credentials := []string{"deadbeef", "secret-token", "auth-token", "new-token", "faza"}
	paths := []string{
		"https://music.example.com/rest/stream?id=1&u=faza&t=deadbeef",
		"https://plex.example.com/library/parts/9/file.flac?X-Plex-Token=secret-token",
		"https://jf.example.com/media/Items/track-1/Download?api_key=new-token",
		"https://abs.example.com/api/items/i1/file/1?token=auth-token",
	}
	for _, path := range paths {
		link, _ := Find(path)
		for _, credential := range credentials {
			if strings.Contains(link.URL, credential) {
				t.Errorf("Find(%q) leaked %q into %q", path, credential, link.URL)
			}
		}
	}
}

// Resolve answers a path's provider page and derived thumbnail from one
// validation pass, so a caller that needs both does not parse the path twice.
func TestResolveAnswersLinkAndThumbnailTogether(t *testing.T) {
	video := Resolve("https://www.youtube.com/watch?v=dQw4w9WgXcQ&list=PLabcdefg")
	if !video.HasLink || video.Link != (Link{Provider: "YouTube", URL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ"}) {
		t.Errorf("video link = %+v, want the canonical YouTube page", video)
	}
	if !video.HasThumbnail || video.Thumbnail != "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg" {
		t.Errorf("video thumbnail = %q, want the derived thumbnail", video.Thumbnail)
	}

	track := Resolve("spotify:track:4uLU6hMCjMI75M1A2tKUQC")
	if !track.HasLink || track.HasThumbnail || track.Link.Provider != "Spotify" {
		t.Errorf("track target = %+v, want only the provider page", track)
	}

	bilibili := Resolve("https://www.bilibili.com/video/BV1JpUpziE3v?p=2")
	if !bilibili.HasLink || bilibili.HasThumbnail || bilibili.Link != (Link{Provider: "Bilibili", URL: "https://www.bilibili.com/video/BV1JpUpziE3v?p=2"}) {
		t.Errorf("bilibili target = %+v, want only the canonical video page", bilibili)
	}

	local := Resolve("/music/song.flac")
	if local.HasLink || local.HasThumbnail {
		t.Errorf("local target = %+v, want a refusal", local)
	}
}

// TestFindTranslatesOpaqueURIs covers the translation mechanism: a URI with no
// public form of its own — spotify:track:<id>, tidal://track/<id>,
// yandex:track:<id>, qobuz://track/<id>, and Cliamp v3's plugin:// paths — is
// translated into one after its id is checked.
func TestFindTranslatesOpaqueURIs(t *testing.T) {
	cases := []struct {
		name string
		path string
		want Link
	}{
		{
			name: "spotify track",
			path: "spotify:track:4uLU6hMCjMI75M1A2tKUQC",
			want: Link{Provider: "Spotify", URL: "https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC"},
		},
		{
			name: "spotify episode",
			path: "spotify:episode:512ojhOuo1ktJprKbVcKyQ",
			want: Link{Provider: "Spotify", URL: "https://open.spotify.com/episode/512ojhOuo1ktJprKbVcKyQ"},
		},
		{
			name: "tidal track",
			path: "tidal://track/123456789",
			want: Link{Provider: "Tidal", URL: "https://tidal.com/browse/track/123456789"},
		},
		{
			name: "yandex track",
			path: "yandex:track:12345678",
			want: Link{Provider: "Yandex Music", URL: "https://music.yandex.ru/track/12345678"},
		},
		{
			name: "qobuz track",
			path: "qobuz://track/123456789",
			want: Link{Provider: "Qobuz", URL: "https://play.qobuz.com/track/123456789"},
		},
		{
			name: "tidal cliamp plugin track",
			path: "plugin://tidal/123456789",
			want: Link{Provider: "Tidal", URL: "https://tidal.com/browse/track/123456789"},
		},
		{
			name: "yandex cliamp plugin track",
			path: "plugin://yandex/12345678",
			want: Link{Provider: "Yandex Music", URL: "https://music.yandex.ru/track/12345678"},
		},
		{
			name: "qobuz cliamp plugin track",
			path: "plugin://qobuz/123456789",
			want: Link{Provider: "Qobuz", URL: "https://play.qobuz.com/track/123456789"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, ok := Find(testCase.path)
			if !ok {
				t.Fatalf("Find(%q) ok=false; want a link", testCase.path)
			}
			if got != testCase.want {
				t.Fatalf("Find(%q) = %+v; want %+v", testCase.path, got, testCase.want)
			}
		})
	}
}

// TestFindPassesThroughYouTubeURLsNarrowedToTheVideo covers the URL mechanism
// and the narrowing rule: a watch URL can carry playlist and tracking
// parameters, and only the video identity may be republished.
func TestFindPassesThroughYouTubeURLsNarrowedToTheVideo(t *testing.T) {
	cases := []struct {
		name string
		path string
		want Link
	}{
		{
			name: "youtube watch",
			path: "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
			want: Link{Provider: "YouTube", URL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ"},
		},
		{
			name: "playlist and time are dropped",
			path: "https://www.youtube.com/watch?v=dQw4w9WgXcQ&list=PLabcdefg&index=4&t=42s",
			want: Link{Provider: "YouTube", URL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ"},
		},
		{
			name: "parameters before the video id still resolve",
			path: "https://www.youtube.com/watch?list=PLabcdefg&v=dQw4w9WgXcQ",
			want: Link{Provider: "YouTube", URL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ"},
		},
		{
			name: "mobile host is normalised",
			path: "https://m.youtube.com/watch?v=dQw4w9WgXcQ",
			want: Link{Provider: "YouTube", URL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ"},
		},
		{
			name: "uppercase host is normalised",
			path: "https://WWW.YouTube.COM/watch?v=dQw4w9WgXcQ",
			want: Link{Provider: "YouTube", URL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ"},
		},
		{
			name: "youtu.be short link",
			path: "https://youtu.be/dQw4w9WgXcQ",
			want: Link{Provider: "YouTube", URL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ"},
		},
		{
			name: "youtube music keeps its host",
			path: "https://music.youtube.com/watch?v=dQw4w9WgXcQ",
			want: Link{Provider: "YouTube Music", URL: "https://music.youtube.com/watch?v=dQw4w9WgXcQ"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, ok := Find(testCase.path)
			if !ok {
				t.Fatalf("Find(%q) ok=false; want a link", testCase.path)
			}
			if got != testCase.want {
				t.Fatalf("Find(%q) = %+v; want %+v", testCase.path, got, testCase.want)
			}
		})
	}
}

// TestFindRebuildsNeteaseURLs covers the second instance of the rebuild
// mechanism. The id is in a fragment in the form cliamp builds and in the
// query in the form the site also accepts, and the published URL is
// constructed from the id either way, so neither the fragment route nor any
// parameter beside it can ride along.
func TestFindRebuildsNeteaseURLs(t *testing.T) {
	cases := []struct {
		name string
		path string
		want Link
	}{
		{
			name: "the fragment form cliamp builds",
			path: "https://music.163.com/#/song?id=17241424",
			want: Link{Provider: "NetEase", URL: "https://music.163.com/song?id=17241424"},
		},
		{
			name: "the fragment-free form",
			path: "https://music.163.com/song?id=17241424",
			want: Link{Provider: "NetEase", URL: "https://music.163.com/song?id=17241424"},
		},
		{
			name: "parameters beside the id are dropped",
			path: "https://music.163.com/#/song?id=17241424&userid=1&from=search",
			want: Link{Provider: "NetEase", URL: "https://music.163.com/song?id=17241424"},
		},
		{
			name: "an uppercase host is normalised",
			path: "https://Music.163.COM/#/song?id=17241424",
			want: Link{Provider: "NetEase", URL: "https://music.163.com/song?id=17241424"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, ok := Find(testCase.path)
			if !ok {
				t.Fatalf("Find(%q) ok=false; want a link", testCase.path)
			}
			if got != testCase.want {
				t.Fatalf("Find(%q) = %+v; want %+v", testCase.path, got, testCase.want)
			}
		})
	}
}

// TestFindRebuildsBilibiliURLs covers Bilibili's instance of the rebuild
// mechanism. The public video path is already in playback state, but only the
// validated BV id and optional numeric part are republished on the canonical
// host; host case and spelling, the "bv" prefix, the trailing slash, tracking
// parameters, and the fragment are normalized or dropped by reconstruction.
func TestFindRebuildsBilibiliURLs(t *testing.T) {
	cases := []struct {
		name string
		path string
		want Link
	}{
		{
			name: "canonical video page",
			path: "https://www.bilibili.com/video/BV1ogUxz3Eoi",
			want: Link{Provider: "Bilibili", URL: "https://www.bilibili.com/video/BV1ogUxz3Eoi"},
		},
		{
			name: "bare host is canonicalized",
			path: "https://bilibili.com/video/BV1ogUxz3Eoi",
			want: Link{Provider: "Bilibili", URL: "https://www.bilibili.com/video/BV1ogUxz3Eoi"},
		},
		{
			name: "mobile host is canonicalized",
			path: "https://m.bilibili.com/video/BV1ogUxz3Eoi",
			want: Link{Provider: "Bilibili", URL: "https://www.bilibili.com/video/BV1ogUxz3Eoi"},
		},
		{
			name: "uppercase host is normalized",
			path: "https://WWW.BILIBILI.COM/video/BV1ogUxz3Eoi",
			want: Link{Provider: "Bilibili", URL: "https://www.bilibili.com/video/BV1ogUxz3Eoi"},
		},
		{
			name: "trailing slash is dropped",
			path: "https://www.bilibili.com/video/BV1ogUxz3Eoi/",
			want: Link{Provider: "Bilibili", URL: "https://www.bilibili.com/video/BV1ogUxz3Eoi"},
		},
		{
			name: "lowercase prefix is canonicalized",
			path: "https://www.bilibili.com/video/bv1ogUxz3Eoi",
			want: Link{Provider: "Bilibili", URL: "https://www.bilibili.com/video/BV1ogUxz3Eoi"},
		},
		{
			name: "multipart part is preserved",
			path: "https://www.bilibili.com/video/BV1JpUpziE3v?p=2",
			want: Link{Provider: "Bilibili", URL: "https://www.bilibili.com/video/BV1JpUpziE3v?p=2"},
		},
		{
			name: "leading zero in the part is normalized",
			path: "https://www.bilibili.com/video/BV1JpUpziE3v?p=02",
			want: Link{Provider: "Bilibili", URL: "https://www.bilibili.com/video/BV1JpUpziE3v?p=2"},
		},
		{
			name: "tracking parameters and fragment are dropped",
			path: "https://www.bilibili.com/video/BV1JpUpziE3v?vd_source=abc&p=2&t=3#reply",
			want: Link{Provider: "Bilibili", URL: "https://www.bilibili.com/video/BV1JpUpziE3v?p=2"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, ok := Find(testCase.path)
			if !ok {
				t.Fatalf("Find(%q) ok=false; want a link", testCase.path)
			}
			if got != testCase.want {
				t.Fatalf("Find(%q) = %+v; want %+v", testCase.path, got, testCase.want)
			}
		})
	}
}

// TestFindPassesThroughPageURLsAfterNarrowing covers the third mechanism. A
// SoundCloud or Mixcloud page has no id to rebuild from, so the path itself is
// republished — after its host is checked against the allowlist, its segment
// count is fixed at two, both segments are held to a bare charset, and the
// query and the fragment are dropped entirely.
func TestFindPassesThroughPageURLsAfterNarrowing(t *testing.T) {
	cases := []struct {
		name string
		path string
		want Link
	}{
		{
			name: "soundcloud page",
			path: "https://soundcloud.com/artist/song",
			want: Link{Provider: "SoundCloud", URL: "https://soundcloud.com/artist/song"},
		},
		{
			name: "the query is dropped",
			path: "https://soundcloud.com/artist/song?in=other/sets&si=abc",
			want: Link{Provider: "SoundCloud", URL: "https://soundcloud.com/artist/song"},
		},
		{
			name: "the mobile host is normalised",
			path: "https://m.soundcloud.com/artist/song",
			want: Link{Provider: "SoundCloud", URL: "https://soundcloud.com/artist/song"},
		},
		{
			name: "the uppercase host is normalised",
			path: "https://SOUNDCLOUD.COM/artist/song",
			want: Link{Provider: "SoundCloud", URL: "https://soundcloud.com/artist/song"},
		},
		{
			name: "an underscore is a slug character",
			path: "https://soundcloud.com/ac_dc/back_in_black",
			want: Link{Provider: "SoundCloud", URL: "https://soundcloud.com/ac_dc/back_in_black"},
		},
		{
			name: "mixcloud page",
			path: "https://www.mixcloud.com/artist/show",
			want: Link{Provider: "Mixcloud", URL: "https://www.mixcloud.com/artist/show"},
		},
		{
			name: "mixcloud trailing slash is normalised away",
			path: "https://www.mixcloud.com/artist/show/",
			want: Link{Provider: "Mixcloud", URL: "https://www.mixcloud.com/artist/show"},
		},
		{
			name: "the fragment is dropped",
			path: "https://www.mixcloud.com/artist/show#t=1m",
			want: Link{Provider: "Mixcloud", URL: "https://www.mixcloud.com/artist/show"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, ok := Find(testCase.path)
			if !ok {
				t.Fatalf("Find(%q) ok=false; want a link", testCase.path)
			}
			if got != testCase.want {
				t.Fatalf("Find(%q) = %+v; want %+v", testCase.path, got, testCase.want)
			}
		})
	}
}

// TestSoundCloudTrackOnlyNamesSoundCloudTracks is the guard the artwork source
// asks about the same page the card links to. A path another provider owns, a
// SoundCloud profile or set, and a local file are refusals, not a request made
// against a URL that does not describe the track.
func TestSoundCloudTrackOnlyNamesSoundCloudTracks(t *testing.T) {
	cases := []struct {
		name string
		path string
		want string
	}{
		{"soundcloud page", "https://soundcloud.com/artist/song", "https://soundcloud.com/artist/song"},
		{"query dropped", "https://soundcloud.com/artist/song?in=other/sets", "https://soundcloud.com/artist/song"},
		{"mobile host normalised", "https://m.soundcloud.com/artist/song", "https://soundcloud.com/artist/song"},
		{"trailing slash normalised", "https://soundcloud.com/artist/song/", "https://soundcloud.com/artist/song"},
		{"profile tab", "https://soundcloud.com/artist/tracks", ""},
		{"set", "https://soundcloud.com/artist/sets/summer", ""},
		{"profile", "https://soundcloud.com/artist", ""},
		{"mixcloud page", "https://www.mixcloud.com/artist/show", ""},
		{"spotify uri", "spotify:track:4uLU6hMCjMI75M1A2tKUQC", ""},
		{"local file", "/music/song.flac", ""},
		{"empty", "", ""},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, ok := SoundCloudTrack(testCase.path)
			if ok != (testCase.want != "") {
				t.Fatalf("SoundCloudTrack(%q) ok=%v; want %v", testCase.path, ok, testCase.want != "")
			}
			if got != testCase.want {
				t.Errorf("SoundCloudTrack(%q) = %q; want %q", testCase.path, got, testCase.want)
			}
		})
	}
}

// TestArtistSearchEscapesTheName covers the one string this package composes
// rather than translates: the artist name comes from metadata and can contain
// separators that would otherwise break the route.
func TestArtistSearchEscapesTheName(t *testing.T) {
	cases := []struct {
		name string
		path string
		want string
	}{
		{
			name: "Spotify",
			path: "spotify:track:4uLU6hMCjMI75M1A2tKUQC",
			want: "https://open.spotify.com/search/AC%2FDC",
		},
		{
			name: "YouTube",
			path: "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
			want: "https://www.youtube.com/results?search_query=AC%2FDC",
		},
		{
			name: "YouTube Music",
			path: "https://music.youtube.com/watch?v=dQw4w9WgXcQ",
			want: "https://music.youtube.com/search?q=AC%2FDC",
		},
		{
			name: "SoundCloud",
			path: "https://soundcloud.com/artist/song",
			want: "https://soundcloud.com/search?q=AC%2FDC",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			link, ok := Find(testCase.path)
			if !ok {
				t.Fatalf("Find(%q) ok=false; want a link", testCase.path)
			}
			got, hasSearch := link.ArtistSearch("AC/DC")
			if !hasSearch {
				t.Fatalf("%s has no artist search; want one", testCase.name)
			}
			if got != testCase.want {
				t.Fatalf("%s artist search = %q; want %q", testCase.name, got, testCase.want)
			}
		})
	}
}

// TestArtistSearchRefusesAnEmptyName covers the one input it cannot compose a
// route for: a track with no artist has nothing to search for.
func TestArtistSearchRefusesAnEmptyName(t *testing.T) {
	link, ok := Find("spotify:track:4uLU6hMCjMI75M1A2tKUQC")
	if !ok {
		t.Fatal("Find(spotify track) ok=false; want a link")
	}
	for _, name := range []string{"", "   "} {
		if got, hasSearch := link.ArtistSearch(name); hasSearch {
			t.Errorf("ArtistSearch(%q) = %q, true; want false", name, got)
		}
	}
}

// linkablePaths is one path per shape Find accepts. It is the accept side of
// refusedPaths, and it exists for the guards below rather than for its own
// assertions: every row must still be accepted, and the provider it yields
// must have an artist decision in its definition.
//
// Adding a provider to Find means adding its row here. That one duplicated
// path per provider is deliberate — the assertions on the exact URL belong to
// the test for the mechanism that builds it, while this list only asks which
// providers exist, which is the question the guards need answered.
var linkablePaths = []struct {
	name string
	path string
}{
	{"spotify track", "spotify:track:4uLU6hMCjMI75M1A2tKUQC"},
	{"spotify episode", "spotify:episode:512ojhOuo1ktJprKbVcKyQ"},
	{"youtube watch", "https://www.youtube.com/watch?v=dQw4w9WgXcQ"},
	{"youtube music watch", "https://music.youtube.com/watch?v=dQw4w9WgXcQ"},
	{"tidal track", "tidal://track/123456789"},
	{"yandex track", "yandex:track:12345678"},
	{"qobuz track", "qobuz://track/123456789"},
	{"tidal cliamp plugin track", "plugin://tidal/123456789"},
	{"yandex cliamp plugin track", "plugin://yandex/12345678"},
	{"qobuz cliamp plugin track", "plugin://qobuz/123456789"},
	{"netease song", "https://music.163.com/#/song?id=17241424"},
	{"soundcloud page", "https://soundcloud.com/artist/song"},
	{"mixcloud page", "https://www.mixcloud.com/artist/show"},
	{"bilibili video", "https://www.bilibili.com/video/BV1ogUxz3Eoi?p=2"},
}

// TestEveryLinkableProviderHasAnArtistRoute drives the accept corpus and
// checks the artist decision owned by the provider definition. A routed
// provider must offer a search, while a route-less provider must carry an
// explicit catalog-only reason rather than being omitted from the registry.
func TestEveryLinkableProviderHasAnArtistRoute(t *testing.T) {
	for _, testCase := range linkablePaths {
		t.Run(testCase.name, func(t *testing.T) {
			link, ok := Find(testCase.path)
			if !ok {
				t.Fatalf("Find(%q) ok=false; want a link", testCase.path)
			}
			definition, ok := definitionNamed(link.Provider)
			if !ok {
				t.Fatalf("%s has no provider definition", link.Provider)
			}
			if definition.ArtistSearch != nil {
				if _, hasRoute := link.ArtistSearch("AC/DC"); !hasRoute {
					t.Fatalf("%s has an artist route but Find resulted in no search", link.Provider)
				}
				return
			}
			if strings.TrimSpace(definition.RouteLessReason) == "" {
				t.Fatalf("%s has no artist route and no route-less reason", link.Provider)
			}
		})
	}
}

// definitionNamed returns the registry entry with the given display name.
func definitionNamed(name string) (Definition, bool) {
	for _, definition := range definitions {
		if definition.Name == name {
			return definition, true
		}
	}
	return Definition{}, false
}

// TestEveryLinkableDefinitionIsExercisedByAPositivePath closes the direction
// the corpus test above cannot see: a linkable definition added to the
// registry with no accepted path would be invisible to the corpus. The corpus
// is the accept side of refusedPaths, and this guard requires it to name every
// linkable provider. The exact-URL tests cover the mechanisms; this one asks
// whether every registry source is reachable.
func TestEveryLinkableDefinitionIsExercisedByAPositivePath(t *testing.T) {
	seen := make(map[string]bool)
	for _, testCase := range linkablePaths {
		target := Resolve(testCase.path)
		if !target.HasLink {
			t.Fatalf("Resolve(%q) has no link; want %s", testCase.path, testCase.name)
		}
		seen[target.Link.Provider] = true
	}
	for _, definition := range definitions {
		if definition.Status != StatusLinkable {
			continue
		}
		if !seen[definition.Name] {
			t.Errorf("%s is linkable but has no accepted path in linkablePaths", definition.Name)
		}
	}
}

// TestEveryLinkableDefinitionHasAnArtistDecision walks the registry itself,
// not the corpus, so a linkable definition added in one place is measured in
// the same change. A provider cannot be linkable without either an artist
// search route or an explicit catalog-only reason, and a non-linkable entry
// cannot silently carry an artist route.
func TestEveryLinkableDefinitionHasAnArtistDecision(t *testing.T) {
	for _, definition := range definitions {
		t.Run(definition.Name, func(t *testing.T) {
			link := Link{Provider: definition.Name}
			_, hasRoute := link.ArtistSearch("AC/DC")
			if definition.Status != StatusLinkable {
				if hasRoute {
					t.Fatal("non-linkable definition has an artist search route")
				}
				return
			}
			if hasRoute != (definition.ArtistSearch != nil) {
				t.Fatalf("ArtistSearch route = %v; definition has route = %v",
					hasRoute, definition.ArtistSearch != nil)
			}
			if definition.ArtistSearch == nil && strings.TrimSpace(definition.RouteLessReason) == "" {
				t.Fatal("linkable definition has no artist route and no route-less reason")
			}
			if definition.ArtistSearch != nil && strings.TrimSpace(definition.RouteLessReason) != "" {
				t.Fatal("definition declares both an artist route and a route-less reason")
			}
		})
	}
}
