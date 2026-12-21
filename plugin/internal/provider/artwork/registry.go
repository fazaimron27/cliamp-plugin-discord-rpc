// Package providerartwork implements provider-specific artwork sources.
//
// The network, cache, and error policies for a provider live beside its path
// and host rules under internal/provider, while internal/artwork holds only the
// generic merge, the placement contract, and the general catalogs. The core
// never names a provider; the engine supplies these sources through the generic
// artwork.ProviderSource contract.
package providerartwork

// This file owns the explicit list of provider artwork sources, matching the
// explicit registry order in internal/provider. Nothing registers itself, so
// adding a provider source is a visible edit here beside its own file.

import (
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/artwork"
)

// DefaultSources returns the provider-specific artwork sources configured for
// the plugin, in explicit order. Adding a source means adding it here and in
// its provider artwork file; the generic artwork pipeline stays unchanged.
func DefaultSources(fetcher artwork.Fetcher, now func() time.Time) []artwork.ProviderSource {
	options := []SoundCloudOption{WithSoundCloudFetcher(fetcher)}
	if now != nil {
		options = append(options, WithSoundCloudClock(now))
	}
	return []artwork.ProviderSource{
		NewSoundCloud(options...),
	}
}
