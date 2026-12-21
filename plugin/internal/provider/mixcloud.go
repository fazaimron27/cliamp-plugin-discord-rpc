package provider

// This file owns everything Mixcloud-specific: its canonical www host, the
// page pass-through rules that keep profile tabs out, the cover host its
// playback state may carry, and its catalog-only artist decision.

const (
	mixcloudName = "Mixcloud"
	mixcloudHost = "mixcloud.com"
)

var mixcloudDefinition = Definition{
	ID:              Mixcloud,
	Name:            mixcloudName,
	Category:        CategoryStreaming,
	Status:          StatusLinkable,
	CoverHosts:      []string{"thumbnailer.mixcloud.com"},
	RouteLessReason: routeLessReason,
	match: matchPage(pageSpec{
		host:          mixcloudHost,
		canonicalHost: "www." + mixcloudHost,
		reservedSecond: []string{
			"stream", "uploads", "favorites", "listens", "playlists",
		},
	}),
}
