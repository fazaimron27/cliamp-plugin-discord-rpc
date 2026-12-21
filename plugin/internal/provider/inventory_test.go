package provider

// This file guards the closed 26-source inventory: every Cliamp source is
// named once with its category, linkable entries own a matcher and an artist
// decision, non-linkable entries declare why they refuse, and every cover host
// has exactly one provider owner.

import (
	"net/url"
	"strings"
	"testing"
)

// expectedSources is the complete Cliamp source list in registry order. The
// linkable entries come first in the order Resolve walks them; the rest are
// inventory-only sources.
var expectedSources = []struct {
	id       ID
	name     string
	category Category
}{
	{Spotify, "Spotify", CategoryStreaming},
	{Tidal, "Tidal", CategoryStreaming},
	{YandexMusic, "Yandex Music", CategoryStreaming},
	{Qobuz, "Qobuz", CategoryStreaming},
	{YouTube, "YouTube", CategoryStreaming},
	{YouTubeMusic, "YouTube Music", CategoryStreaming},
	{NetEase, "NetEase", CategoryStreaming},
	{SoundCloud, "SoundCloud", CategoryStreaming},
	{Mixcloud, "Mixcloud", CategoryStreaming},
	{IBroadcast, "iBroadcast", CategoryStreaming},
	{Telegram, "Telegram", CategoryStreaming},
	{Bandcamp, "Bandcamp", CategoryStreaming},
	{Bilibili, "Bilibili", CategoryStreaming},
	{Plex, "Plex", CategorySelfHosted},
	{Jellyfin, "Jellyfin", CategorySelfHosted},
	{Emby, "Emby", CategorySelfHosted},
	{Navidrome, "Navidrome", CategorySelfHosted},
	{Lyrion, "Lyrion", CategorySelfHosted},
	{Audiobookshelf, "Audiobookshelf", CategorySelfHosted},
	{LocalFiles, "Local files", CategoryLocal},
	{M3UAndPLS, "M3U and PLS", CategoryLocal},
	{SSH, "SSH", CategoryLocal},
	{InternetRadio, "Internet radio", CategoryRadio},
	{CliampRadio, "cliamp radio", CategoryRadio},
	{Podcasts, "Podcasts", CategoryPodcasts},
	{Xiaoyuzhou, "Xiaoyuzhou", CategoryPodcasts},
}

// TestRegistryCoversEveryCliampSource is the inventory guard: the closed
// registry has exactly Cliamp's 26 sources, in a deterministic order, with one
// ID and display name each and the source-page category counts.
func TestRegistryCoversEveryCliampSource(t *testing.T) {
	if len(definitions) != len(expectedSources) {
		t.Fatalf("registry has %d definitions; want %d", len(definitions), len(expectedSources))
	}
	wantCounts := map[Category]int{
		CategoryStreaming:  13,
		CategorySelfHosted: 6,
		CategoryLocal:      3,
		CategoryRadio:      2,
		CategoryPodcasts:   2,
	}
	gotCounts := make(map[Category]int)
	seenIDs := make(map[ID]bool)
	seenNames := make(map[string]bool)
	for index, definition := range definitions {
		expected := expectedSources[index]
		if definition.ID != expected.id || definition.Name != expected.name || definition.Category != expected.category {
			t.Errorf("definition %d = (%q, %q, %q); want (%q, %q, %q)",
				index, definition.ID, definition.Name, definition.Category,
				expected.id, expected.name, expected.category)
		}
		if seenIDs[definition.ID] {
			t.Errorf("duplicate provider ID %q", definition.ID)
		}
		seenIDs[definition.ID] = true
		if seenNames[definition.Name] {
			t.Errorf("duplicate provider name %q", definition.Name)
		}
		seenNames[definition.Name] = true
		gotCounts[definition.Category]++
	}
	for category, want := range wantCounts {
		if got := gotCounts[category]; got != want {
			t.Errorf("%s sources = %d; want %d", category, got, want)
		}
	}
}

// TestEveryDefinitionDeclaresItsPolicy is the completeness guard: a linkable
// source must have a matcher and an artist decision, and a non-linkable source
// must have a status, a reason, and no way to publish a link, cover, or artist
// route. Adding a source to the registry therefore requires stating its policy
// instead of leaving an implicit hole.
func TestEveryDefinitionDeclaresItsPolicy(t *testing.T) {
	for _, definition := range definitions {
		t.Run(string(definition.ID), func(t *testing.T) {
			if strings.TrimSpace(definition.Name) == "" {
				t.Fatal("definition has no name")
			}
			switch definition.Status {
			case StatusLinkable:
				if definition.match == nil {
					t.Fatal("linkable definition has no matcher")
				}
				if definition.ArtistSearch == nil && strings.TrimSpace(definition.RouteLessReason) == "" {
					t.Fatal("linkable definition has no artist route or route-less reason")
				}
				if definition.ArtistSearch != nil && strings.TrimSpace(definition.RouteLessReason) != "" {
					t.Fatal("linkable definition declares both an artist route and a route-less reason")
				}
			case StatusCandidate, StatusPrivate, StatusLocal, StatusStream,
				StatusContainer, StatusLostIdentity:
				if definition.match != nil {
					t.Fatal("non-linkable definition has a path matcher")
				}
				if strings.TrimSpace(definition.Reason) == "" {
					t.Fatal("non-linkable definition has no reason")
				}
				if len(definition.CoverHosts) != 0 {
					t.Fatal("non-linkable definition declares cover hosts")
				}
				if definition.ArtistSearch != nil || strings.TrimSpace(definition.RouteLessReason) != "" {
					t.Fatal("non-linkable definition declares an artist route decision")
				}
			default:
				t.Fatalf("unknown status %q", definition.Status)
			}
		})
	}
}

// TestCoverHostsBelongToOneProviderEach guards the provider ownership of the
// cover-host allowlist. Every host is a bare lowercase hostname, belongs to
// exactly one provider, and the 13 hosts are the same exact set the plugin
// published before the registry existed. i.ytimg.com is deliberately absent:
// derived thumbnails are constructed by the YouTube matchers, never accepted
// as carried covers.
func TestCoverHostsBelongToOneProviderEach(t *testing.T) {
	want := map[string]ID{
		"i.scdn.co":                Spotify,
		"thumbnailer.mixcloud.com": Mixcloud,
		"resources.tidal.com":      Tidal,
		"avatars.yandex.net":       YandexMusic,
		"static.qobuz.com":         Qobuz,
		"p1.music.126.net":         NetEase,
		"p2.music.126.net":         NetEase,
		"p3.music.126.net":         NetEase,
		"p4.music.126.net":         NetEase,
		"i1.sndcdn.com":            SoundCloud,
		"i2.sndcdn.com":            SoundCloud,
		"i3.sndcdn.com":            SoundCloud,
		"i4.sndcdn.com":            SoundCloud,
	}
	owners := make(map[string]ID)
	for _, definition := range definitions {
		for _, host := range definition.CoverHosts {
			if host == "" || host != strings.ToLower(host) {
				t.Errorf("%s cover host %q is not a lowercase hostname", definition.ID, host)
			}
			parsed, err := url.Parse("https://" + host + "/")
			if err != nil || parsed.Hostname() != host || parsed.User != nil ||
				parsed.Path != "/" || parsed.RawQuery != "" || parsed.Fragment != "" {
				t.Errorf("%s cover host %q is not a bare hostname", definition.ID, host)
			}
			if owner, duplicate := owners[host]; duplicate {
				t.Errorf("cover host %q belongs to both %s and %s", host, owner, definition.ID)
			}
			owners[host] = definition.ID
		}
	}
	if len(owners) != len(want) {
		t.Errorf("cover host count = %d; want %d", len(owners), len(want))
	}
	for host, wantOwner := range want {
		gotOwner, ok := owners[host]
		if !ok {
			t.Errorf("cover host %q is missing from the registry", host)
			continue
		}
		if gotOwner != wantOwner {
			t.Errorf("cover host %q belongs to %s; want %s", host, gotOwner, wantOwner)
		}
	}
	for host, owner := range owners {
		if _, ok := want[host]; !ok {
			t.Errorf("%s declares unexpected cover host %q", owner, host)
		}
	}
	if _, ok := owners["i.ytimg.com"]; ok {
		t.Error("i.ytimg.com is a derived-thumbnail host, not a carried-cover host")
	}
}
