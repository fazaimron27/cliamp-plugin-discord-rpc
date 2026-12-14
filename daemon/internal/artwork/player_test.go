package artwork_test

// This file tests the two rules that decide whether the player's artwork may be
// published: the answer must be about the track being reported, and the URL
// must be on a host known to serve public artwork. The first is a race the
// player cannot help — it answers from live state — and the second is the
// allowlist that keeps a self-hosted cover URL or a feed's own host off the
// card.

import (
	"context"
	"errors"
	"testing"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/artwork"
	cliampipc "github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/cliamp"
)

// snapshotOf builds the answer a running Cliamp would give for one track.
func snapshotOf(path, art string) cliampipc.Snapshot {
	var snapshot cliampipc.Snapshot
	snapshot.Track.Path = path
	snapshot.Track.AlbumArtURL = art
	return snapshot
}

// playerAnswering returns a Player whose socket is stubbed with a fixed answer.
func playerAnswering(snapshot cliampipc.Snapshot) *artwork.Player {
	return &artwork.Player{
		Socket: "/nonexistent/cliamp.sock",
		State: func(context.Context, string) (cliampipc.Snapshot, error) {
			return snapshot, nil
		},
	}
}

// TestPlayerAcceptsAnAllowlistedHost is the happy path: each host on the
// allowlist is published unchanged.
func TestPlayerAcceptsAnAllowlistedHost(t *testing.T) {
	urls := []string{
		"https://i.scdn.co/image/ab67616d0000b273",
		"https://thumbnailer.mixcloud.com/unsafe/600x600/extaudio/1/a/6/1/x.jpg",
		"https://i1.sndcdn.com/artworks-abc-t500x500.jpg",
		"https://i4.sndcdn.com/artworks-abc-t500x500.jpg",
		"https://I.SCDN.CO/image/ab67616d0000b273",
	}
	for _, url := range urls {
		player := playerAnswering(snapshotOf("spotify:track:abc", url))
		info := player.Resolve(context.Background(), artwork.Request{Path: "spotify:track:abc"})
		if info.Image != url {
			t.Errorf("Resolve() Image = %q; want %q", info.Image, url)
		}
	}
}

// A plugin that publishes the cover has already answered, so the snapshot value
// is used without opening a state.get connection. This is the per-track round
// trip the field exists to remove.
func TestPlayerUsesTheSnapshotCoverWithoutAskingTheSocket(t *testing.T) {
	asked := 0
	player := &artwork.Player{State: func(context.Context, string) (cliampipc.Snapshot, error) {
		asked++
		return snapshotOf("spotify:track:abc", "https://i.scdn.co/image/socket"), nil
	}}
	info := player.Resolve(context.Background(), artwork.Request{
		Path:        "spotify:track:abc",
		AlbumArtURL: "https://i.scdn.co/image/snapshot",
	})
	if info.Image != "https://i.scdn.co/image/snapshot" {
		t.Errorf("Resolve() Image = %q; want the snapshot cover", info.Image)
	}
	if asked != 0 {
		t.Errorf("state.get was asked %d times; want 0 when the snapshot carries a cover", asked)
	}
}

// A snapshot cover that cannot be published is a miss, not a reason to ask the
// player again: the player answers from the same live state and would report
// the same file:// or feed URL, so the socket would cost its timeout for
// nothing.
func TestPlayerRefusesASnapshotCoverWithoutAskingTheSocket(t *testing.T) {
	urls := []string{
		"file:///home/user/.local/share/cliamp/art/a.jpg",
		"https://podcast.example.com/cover.jpg",
		"http://i.scdn.co/image/x",
		"data:image/png;base64,AAAA",
	}
	for _, url := range urls {
		asked := 0
		player := &artwork.Player{State: func(context.Context, string) (cliampipc.Snapshot, error) {
			asked++
			return snapshotOf("spotify:track:abc", "https://i.scdn.co/image/socket"), nil
		}}
		info := player.Resolve(context.Background(), artwork.Request{
			Path:        "spotify:track:abc",
			AlbumArtURL: url,
		})
		if info.Image != "" {
			t.Errorf("Resolve() published %q for snapshot cover %q", info.Image, url)
		}
		if asked != 0 {
			t.Errorf("state.get was asked %d times for snapshot cover %q; want 0", asked, url)
		}
	}
}

// An empty snapshot cover is the older plugin, whose state.get answer is still
// usable when it matches the track and the host allowlist.
func TestPlayerFallsBackToTheSocketWhenTheSnapshotHasNoCover(t *testing.T) {
	player := playerAnswering(snapshotOf("spotify:track:abc", "https://i.scdn.co/image/x"))
	info := player.Resolve(context.Background(), artwork.Request{Path: "spotify:track:abc"})
	if info.Image != "https://i.scdn.co/image/x" {
		t.Errorf("Resolve() Image = %q; want the state.get answer", info.Image)
	}
}

// TestPlayerRefusesEveryUnpublishableURL is the allowlist guard. Each case is a
// value a provider or a feed has actually produced, or one a lookalike host
// would need: a local tag's file URL, a feed's own host, a self-hosted cover
// URL carrying a token, and three spellings that must not fold into an
// allowlisted host.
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
		"not a url at all",
	}
	for _, url := range urls {
		player := playerAnswering(snapshotOf("spotify:track:abc", url))
		info := player.Resolve(context.Background(), artwork.Request{Path: "spotify:track:abc"})
		if info.Image != "" {
			t.Errorf("Resolve() published %q for %q; want an empty image", info.Image, url)
		}
	}
}

// TestPlayerRefusesTheConfiguredArtworkServer pins the one remote cover the
// snapshot can still carry without a row: iBroadcast's ArtworkFor reaches the
// snapshot, but its host is artwork.ibroadcast.com or the artwork_server the
// owner configured, so the daemon cannot pin it. The provider CDNs now have
// rows because their providers emit the URL; the allowlist test is their guard.
func TestPlayerRefusesTheConfiguredArtworkServer(t *testing.T) {
	urls := []string{
		"https://artwork.ibroadcast.com/artwork/1234-300",
		"https://artwork.example.net/artwork/1234-300",
	}
	for _, url := range urls {
		player := playerAnswering(snapshotOf("ibroadcast:track:1234", url))
		info := player.Resolve(context.Background(), artwork.Request{
			Path: "ibroadcast:track:1234",
		})
		if info.Image != "" {
			t.Errorf("Resolve() published %q; want the host refused", info.Image)
		}
	}
}

// TestPlayerRefusesAnAnswerAboutAnotherTrack is the staleness guard. The player
// answers from live state, so an answer that arrives after the track changed
// describes a different track and its artwork must not be used.
func TestPlayerRefusesAnAnswerAboutAnotherTrack(t *testing.T) {
	player := playerAnswering(snapshotOf("spotify:track:next", "https://i.scdn.co/image/next"))
	info := player.Resolve(context.Background(), artwork.Request{Path: "spotify:track:abc"})
	if info.Image != "" {
		t.Errorf("Resolve() Image = %q; want an empty image for a stale answer", info.Image)
	}
}

// TestPlayerRefusesANearMissPath pins the strictness of the match. The plugin's
// path and Cliamp's are produced independently, so a difference of a query, a
// fragment or a case is a miss rather than a guess.
func TestPlayerRefusesANearMissPath(t *testing.T) {
	paths := []string{
		"spotify:track:abc?si=1",
		"spotify:track:abc#fragment",
		"Spotify:track:abc",
		" spotify:track:abc",
		"spotify:track:abcd",
	}
	for _, path := range paths {
		player := playerAnswering(snapshotOf(path, "https://i.scdn.co/image/x"))
		info := player.Resolve(context.Background(), artwork.Request{Path: "spotify:track:abc"})
		if info.Image != "" {
			t.Errorf("Resolve() accepted %q as %q; want a miss", path, "spotify:track:abc")
		}
	}
}

// TestPlayerTreatsAFailedRequestAsAbsence covers degradation. A build that
// predates state.get, a socket nobody is listening on and a closed connection
// are all the absence of artwork, not an error worth reporting.
func TestPlayerTreatsAFailedRequestAsAbsence(t *testing.T) {
	player := &artwork.Player{
		Socket: "/nonexistent/cliamp.sock",
		State: func(context.Context, string) (cliampipc.Snapshot, error) {
			return cliampipc.Snapshot{}, errors.New("no listener on socket")
		},
	}
	info := player.Resolve(context.Background(), artwork.Request{Path: "spotify:track:abc"})
	if info.Image != "" {
		t.Errorf("Resolve() Image = %q; want an empty image", info.Image)
	}
}

// Usable is the same rule the resolver applies to a candidate image, exported
// for the loop's coverage decision. It must accept exactly the allowlisted
// hosts and nothing that merely looks like one.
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
		if got := artwork.Usable(testCase.url); got != testCase.want {
			t.Errorf("Usable(%q) = %v, want %v", testCase.url, got, testCase.want)
		}
	}
}
