package provider

// This file guards the cover-host gate itself. The authoritative host list is
// per-provider in each provider's definition file; these cases pin the shared
// behaviour every candidate image goes through: clean HTTPS, exact host
// equality after case folding, and no derived-thumbnail hosts accepted as
// carried covers.

import "testing"

func TestCoverURLKeepsDerivedThumbnailsAndLookalikesOut(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"https://i.scdn.co/image/x", "https://i.scdn.co/image/x"},
		{"  https://i2.sndcdn.com/artworks-x.jpg  ", "https://i2.sndcdn.com/artworks-x.jpg"},
		{"https://I1.SNDCDN.COM/artworks-x.jpg", "https://I1.SNDCDN.COM/artworks-x.jpg"},
		{"https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg", ""},
		{"https://m.i.scdn.co/image/x", ""},
		{"https://i.scdn.co.evil.example/image/x", ""},
		{"https://user:pass@i.scdn.co/image/x", ""},
		{"http://i.scdn.co/image/x", ""},
		{"file:///tmp/cover.jpg", ""},
		{"", ""},
		{"   ", ""},
	}
	for _, testCase := range cases {
		if got := CoverURL(testCase.raw); got != testCase.want {
			t.Errorf("CoverURL(%q) = %q; want %q", testCase.raw, got, testCase.want)
		}
	}
}
