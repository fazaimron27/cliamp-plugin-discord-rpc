package artwork

// This file holds the generic contract for provider-specific artwork sources.
// The core lookup knows only these types and placement slots; concrete sources
// live under internal/provider/artwork, so adding or changing a provider never
// edits the artwork pipeline itself.

import (
	"context"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/provider"
)

// Placement names where a provider-specific source sits in the artwork ladder.
type Placement string

const (
	// PlacementTrackArtwork is provider-owned track artwork. It is consulted
	// after the derived thumbnail and player cover are known, after Last.fm has
	// supplied catalog pages, and before MusicBrainz; its image outranks the
	// catalog images but never the derived thumbnail or the player cover.
	PlacementTrackArtwork Placement = "track-artwork"
)

// ProviderResult is what one provider-specific source contributes. An empty
// field means the source supplied nothing for it. The core validates Image
// through the provider cover-host gate before merging it, so a source cannot
// publish a destination outside the allowlist by returning it here.
type ProviderResult struct {
	Image string
}

// ProviderSource is one provider-specific network artwork source. Handles must
// be free of I/O so an unrelated track costs nothing; Resolve makes at most one
// HTTP request per step.
type ProviderSource interface {
	// Placement reports where the source participates in the artwork ladder.
	Placement() Placement
	// Handles reports whether target is a path this source can answer for.
	Handles(target provider.Target) bool
	// Resolve performs the provider lookup for target and returns its
	// contribution. An error is reported beside the merged answer. The returned
	// image still passes through the cover-host gate in Lookup.
	Resolve(ctx context.Context, request Request, target provider.Target) (ProviderResult, error)
}

// pacedProviderSource is optionally implemented by a source that must wait
// between requests. Lookup returns the wait to the caller's timer rather than
// sleeping inside a guest callback.
type pacedProviderSource interface {
	PaceWait() time.Duration
}
