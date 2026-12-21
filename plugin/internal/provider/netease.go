package provider

// This file owns everything NetEase-specific: the host allowlist, the song
// route and id rules, the canonical page that is rebuilt from the validated
// id, the cover hosts its playback state may carry, and its catalog-only
// artist decision.

import (
	"fmt"
	"net/url"
)

const (
	neteaseName      = "NetEase"
	neteaseHost      = "music.163.com"
	neteaseSongRoute = "/song"
	neteasePage      = "https://music.163.com/song?id=%s"
)

var neteaseDefinition = Definition{
	ID:              NetEase,
	Name:            neteaseName,
	Category:        CategoryStreaming,
	Status:          StatusLinkable,
	CoverHosts:      []string{"p1.music.126.net", "p2.music.126.net", "p3.music.126.net", "p4.music.126.net"},
	RouteLessReason: routeLessReason,
	match:           matchNetease(),
}

// matchNetease handles the rebuild mechanism for NetEase. The published URL is
// constructed from the validated id rather than reused, so the fragment route,
// a parameter beside the id, and the host itself cannot ride along.
func matchNetease() matcher {
	return func(path string) (Target, matchOutcome) {
		parsed, ok := PublishableHTTPS(path)
		if !ok {
			return Target{}, noMatch
		}
		if normaliseHost(parsed.Hostname()) != neteaseHost {
			return Target{}, noMatch
		}
		id, ok := neteaseID(parsed)
		if !ok {
			return Target{}, refused
		}
		return Target{
			Link:    Link{URL: fmt.Sprintf(neteasePage, id)},
			HasLink: true,
		}, accepted
	}
}

// neteaseID reads the song id from either form: the "#/song?id=<id>" fragment
// cliamp builds, and the plain "?id=<id>" that the site accepts and that
// survives a client which mangles fragments. A fragment addressing anything
// else is refused rather than read, and so is an id-free path on another
// route, because publishing a song page for an album's id is exactly the
// wrong-page failure this package exists to refuse.
func neteaseID(parsed *url.URL) (string, bool) {
	if parsed.Fragment != "" {
		route, err := url.Parse(parsed.Fragment)
		if err != nil || route.Path != neteaseSongRoute {
			return "", false
		}
		return neteaseSongID(route.Query().Get("id"))
	}
	if parsed.Path != "" && parsed.Path != "/" && parsed.Path != neteaseSongRoute {
		return "", false
	}
	return neteaseSongID(parsed.Query().Get("id"))
}

// neteaseSongID reports the id if it is one, and the empty string otherwise.
func neteaseSongID(id string) (string, bool) {
	if !isNumericID(id) {
		return "", false
	}
	return id, true
}
