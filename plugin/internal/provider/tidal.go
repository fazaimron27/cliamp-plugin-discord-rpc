package provider

// This file owns everything Tidal-specific: its legacy and plugin URI
// prefixes, the decimal track id rule, the canonical track page, the cover
// host its playback state may carry, and its catalog-only artist decision.

const (
	tidalName         = "Tidal"
	tidalTrackPrefix  = "tidal://track/"
	tidalPluginPrefix = "plugin://tidal/"
	tidalTrackPage    = "https://tidal.com/browse/track/%s"
)

var tidalDefinition = Definition{
	ID:              Tidal,
	Name:            tidalName,
	Category:        CategoryStreaming,
	Status:          StatusLinkable,
	CoverHosts:      []string{"resources.tidal.com"},
	RouteLessReason: routeLessReason,
	match: matchURIs(
		uriTranslation{
			prefix:  tidalTrackPrefix,
			page:    tidalTrackPage,
			validID: isNumericID,
		},
		uriTranslation{
			prefix:  tidalPluginPrefix,
			page:    tidalTrackPage,
			validID: isNumericID,
		},
	),
}
