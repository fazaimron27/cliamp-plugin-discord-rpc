package artwork

// This file tests the two rules that decide whether the snapshot cover may be
// published: the URL must be on a host known to serve public artwork, and the
// allowlist is exact rather than a suffix match.

import (
	"context"
	"testing"
)

func TestPlayerAcceptsAnAllowlistedHost(t *testing.T) {
	urls := []string{
		"https://i.scdn.co/image/ab67616d0000b273",
		"https://thumbnailer.mixcloud.com/unsafe/600x600/extaudio/1/a/6/1/x.jpg",
		"https://i1.sndcdn.com/artworks-abc-t500x500.jpg",
		"https://i4.sndcdn.com/artworks-abc-t500x500.jpg",
		"https://I.SCDN.CO/image/ab67616d0000b273",
	}
	player := &Player{}
	for _, url := range urls {
		info := player.Resolve(context.Background(), Request{Path: "spotify:track:abc", AlbumArtURL: url})
		if info.Image != url {
			t.Errorf("Resolve() Image = %q; want %q", info.Image, url)
		}
	}
}

func TestPlayerRefusesEveryUnpublishableURL(t *testing.T) {
	urls := []string{
		"",
		"   ",
		"file:///home/faza/.local/share/cliamp/art-cache/abc.jpg",
		"http://i.scdn.co/image/ab67616d0000b273",
		"https://podcast.example.com/cover.jpg",
		"https://navidrome.example.com/rest/getCoverArt?id=1&u=faza&t=deadbeef",
		"https://i.scdn.co.evil.example/image/x",
		"https://evilscdn.co/image/x",
		"https://m.i.scdn.co/image/x",
		"https://thumbnailer.mixcloud.com.evil.example/x",
		"https://evilthumbnailer.mixcloud.com/x",
		"https://m.thumbnailer.mixcloud.com/x",
		"https://user:pass@i.scdn.co/image/x",
		"https://artwork.ibroadcast.com/artwork/1234-300",
		"not a url at all",
	}
	player := &Player{}
	for _, url := range urls {
		info := player.Resolve(context.Background(), Request{Path: "spotify:track:abc", AlbumArtURL: url})
		if info.Image != "" {
			t.Errorf("Resolve() published %q for %q; want an empty image", info.Image, url)
		}
	}
}

func TestUsableMatchesTheArtworkAllowlist(t *testing.T) {
	cases := []struct {
		url  string
		want bool
	}{
		{"https://i.scdn.co/image/x", true},
		{"https://thumbnailer.mixcloud.com/x", true},
		{"https://resources.tidal.com/images/1b2c3d4e/640x640.jpg", true},
		{"https://avatars.yandex.net/get-music-content/1/abc/400x400", true},
		{"https://static.qobuz.com/images/covers/ab/cd/abcdef_600.jpg", true},
		{"https://p1.music.126.net/a==/1.jpg", true},
		{"https://p2.music.126.net/a==/1.jpg", true},
		{"https://p3.music.126.net/a==/1.jpg", true},
		{"https://p4.music.126.net/a==/1.jpg", true},
		{"https://I1.SNDCDN.COM/artworks-abc-t500x500.jpg", true},
		{"http://i.scdn.co/image/x", false},
		{"https://i.scdn.co.evil.example/image/x", false},
		{"https://m.i.scdn.co/image/x", false},
		{"https://user:pass@i.scdn.co/image/x", false},
		{"https://resources.tidal.com.evil.example/images/x.jpg", false},
		{"https://m.avatars.yandex.net/get-music-content/1/abc/400x400", false},
		{"https://static.qobuz.com.evil.example/images/x.jpg", false},
		{"https://p5.music.126.net/a==/1.jpg", false},
		{"https://music.126.net/a==/1.jpg", false},
		{"https://sndcdn.com/artworks-abc-t500x500.jpg", false},
		{"https://sndcdn.com.evil.example/artworks-abc-t500x500.jpg", false},
		{"https://i5.sndcdn.com/artworks-abc-t500x500.jpg", false},
		{"https://i1.sndcdn.com.evil.example/artworks-abc-t500x500.jpg", false},
		{"https://a-v2.sndcdn.com/stream", false},
		{"", false},
	}
	for _, testCase := range cases {
		if got := Usable(testCase.url); got != testCase.want {
			t.Errorf("Usable(%q) = %v, want %v", testCase.url, got, testCase.want)
		}
	}
}
