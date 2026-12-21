package provider

// This file owns everything Yandex Music-specific: its legacy and plugin URI
// prefixes, the decimal track id rule, the canonical track page, the cover
// host its playback state may carry, and its catalog-only artist decision.

const (
	yandexName         = "Yandex Music"
	yandexTrackPrefix  = "yandex:track:"
	yandexPluginPrefix = "plugin://yandex/"
	yandexTrackPage    = "https://music.yandex.ru/track/%s"
)

var yandexDefinition = Definition{
	ID:              YandexMusic,
	Name:            yandexName,
	Category:        CategoryStreaming,
	Status:          StatusLinkable,
	CoverHosts:      []string{"avatars.yandex.net"},
	RouteLessReason: routeLessReason,
	match: matchURIs(
		uriTranslation{
			prefix:  yandexTrackPrefix,
			page:    yandexTrackPage,
			validID: isNumericID,
		},
		uriTranslation{
			prefix:  yandexPluginPrefix,
			page:    yandexTrackPage,
			validID: isNumericID,
		},
	),
}
