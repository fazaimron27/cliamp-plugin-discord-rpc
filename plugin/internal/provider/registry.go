package provider

// This file owns the Definition type and the explicit resolution order of the
// closed registry. Each linkable provider supplies one definition from its own
// file; the non-linkable sources are grouped in inventory.go. Nothing registers
// itself through init(), so ordering stays visible here and deterministic.

// routeLessReason is the artist-link decision for a linkable provider with no
// confirmed provider search route: the lookup still falls back to the exact
// catalog artist page in artwork/lookup.go.
const routeLessReason = "no search route confirmed; the artist falls back to Last.fm"

// Definition is one source in the closed inventory. Linkable definitions carry
// a matcher and an artist decision; every other definition carries a status
// and reason instead of a matcher so the inventory is complete without letting
// an unverified source publish anything.
type Definition struct {
	ID       ID
	Name     string
	Category Category
	Status   Status

	// Reason explains why a non-linkable source publishes no path.
	Reason string

	// CoverHosts lists exact, lowercase hostnames whose provider-supplied
	// covers may be published for this source. It is empty when no public
	// cover host has been verified; derived thumbnails stay separate.
	CoverHosts []string

	// ArtistSearch builds the provider's artist search page. It is nil for a
	// route-less provider, which must state RouteLessReason instead.
	ArtistSearch    func(string) string
	RouteLessReason string

	match matcher
}

// definitions is the complete closed inventory of Cliamp's 26 sources.
//
// The linkable entries come first in the order Resolve walks them: opaque URI
// translations, then URL rebuilds for video, NetEase, and Bilibili, then page
// pass-through. The remaining entries have no matcher and exist so coverage,
// ownership, and refusal decisions are explicit rather than omissions.
var definitions = append(linkableDefinitions(), inventoryDefinitions...)

// linkableDefinitions lists the linkable providers in resolution order.
func linkableDefinitions() []Definition {
	return []Definition{
		spotifyDefinition,
		tidalDefinition,
		yandexDefinition,
		qobuzDefinition,
		youtubeDefinition,
		youtubeMusicDefinition,
		neteaseDefinition,
		soundcloudDefinition,
		mixcloudDefinition,
		bilibiliDefinition,
	}
}
