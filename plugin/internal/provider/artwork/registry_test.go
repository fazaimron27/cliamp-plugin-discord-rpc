package providerartwork

// This file guards provider-owned artwork wiring: DefaultSources lists exactly
// one source per declared provider artwork capability, each source has a
// placement the generic core recognizes, and each source handles only its own
// provider's track page.

import (
	"testing"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/artwork"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/provider"
)

var linkableProviderPaths = []string{
	"spotify:track:4uLU6hMCjMI75M1A2tKUQC",
	"tidal://track/123456789",
	"yandex:track:12345678",
	"qobuz://track/123456789",
	"https://www.youtube.com/watch?v=dQw4w9WgXcQ",
	"https://music.youtube.com/watch?v=dQw4w9WgXcQ",
	"https://music.163.com/#/song?id=12345",
	"https://soundcloud.com/artist/song",
	"https://www.mixcloud.com/artist/show",
	"https://www.bilibili.com/video/BV1ogUxz3Eoi?p=2",
}

var expectedProviderArtwork = []struct {
	name string
	path string
}{
	{"SoundCloud", "https://soundcloud.com/artist/song"},
}

func TestDefaultSourcesOwnExactlyOneProviderEach(t *testing.T) {
	sources := DefaultSources(nil, nil)
	if len(sources) != len(expectedProviderArtwork) {
		t.Fatalf("DefaultSources() = %d sources; want %d", len(sources), len(expectedProviderArtwork))
	}
	declaredPaths := make(map[string]bool, len(expectedProviderArtwork))
	for _, expected := range expectedProviderArtwork {
		declaredPaths[expected.path] = true
	}
	for _, path := range linkableProviderPaths {
		if !provider.Resolve(path).HasLink {
			t.Fatalf("sample path %q is not a linkable provider path", path)
		}
	}
	for index, source := range sources {
		if source == nil {
			t.Fatalf("source %d is nil", index)
		}
		if source.Placement() != artwork.PlacementTrackArtwork {
			t.Errorf("source %d Placement() = %q; want %q", index, source.Placement(), artwork.PlacementTrackArtwork)
		}
	}
	for _, expected := range expectedProviderArtwork {
		own := provider.Resolve(expected.path)
		matches := 0
		for index, source := range sources {
			if !source.Handles(own) {
				continue
			}
			matches++
			for _, path := range linkableProviderPaths {
				if path == expected.path {
					continue
				}
				if source.Handles(provider.Resolve(path)) {
					t.Errorf("%s source %d also handles %q; a provider source must only answer its own provider", expected.name, index, path)
				}
			}
		}
		if matches != 1 {
			t.Errorf("%s has %d handling sources; want exactly 1", expected.name, matches)
		}
	}
	for index, source := range sources {
		ownsDeclared := false
		for _, expected := range expectedProviderArtwork {
			if source.Handles(provider.Resolve(expected.path)) {
				ownsDeclared = true
				break
			}
		}
		if !ownsDeclared {
			t.Errorf("source %d handles no declared provider artwork path", index)
		}
		for _, path := range linkableProviderPaths {
			if source.Handles(provider.Resolve(path)) && !declaredPaths[path] {
				t.Errorf("source %d handles undeclared provider path %q", index, path)
			}
		}
	}
}
