package provider

// This file owns everything Qobuz-specific: its legacy and plugin URI
// prefixes, the decimal track id rule, the canonical track page, the cover
// host its playback state may carry, and its catalog-only artist decision.

const (
	qobuzName         = "Qobuz"
	qobuzTrackPrefix  = "qobuz://track/"
	qobuzPluginPrefix = "plugin://qobuz/"
	qobuzTrackPage    = "https://play.qobuz.com/track/%s"
)

var qobuzDefinition = Definition{
	ID:              Qobuz,
	Name:            qobuzName,
	Category:        CategoryStreaming,
	Status:          StatusLinkable,
	CoverHosts:      []string{"static.qobuz.com"},
	RouteLessReason: routeLessReason,
	match: matchURIs(
		uriTranslation{
			prefix:  qobuzTrackPrefix,
			page:    qobuzTrackPage,
			validID: isNumericID,
		},
		uriTranslation{
			prefix:  qobuzPluginPrefix,
			page:    qobuzTrackPage,
			validID: isNumericID,
		},
	),
}
