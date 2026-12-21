package provider

// This file holds the shared allowlist mechanisms that turn a provider's path
// into a public URL: opaque URI translation and page pass-through. The URLs
// and identities each provider owns live in that provider's file, and video,
// NetEase, and Bilibili rebuilds live with their providers too. No mechanism
// performs network or host I/O; a path that matches nothing is published
// nowhere.
//
// The three mechanisms are different in kind, and each one guarantees less
// than the one before it: a URI like spotify:track:<id> has no public form of
// its own and is translated; a YouTube or NetEase URL is already public and is
// published only after its host is checked and its identity rebuilt; a
// SoundCloud or Mixcloud page has no id to rebuild from, so its two validated
// path segments are the identity. All three are allowlists, so an unlisted
// source or a credential-bearing stream URL fails closed.

import (
	"fmt"
	"net/url"
	"strings"
)

// matchOutcome distinguishes a path this matcher does not own from one it owns
// but refuses. A refusal stops Resolve so an invalid identity cannot fall
// through to a later entry.
type matchOutcome int

const (
	noMatch matchOutcome = iota
	accepted
	refused
)

// matcher validates one provider's playback path and returns the public target
// it owns. Resolve fills in the provider name from the definition after an
// accepted match, so the definition remains the single source of identity.
type matcher func(path string) (Target, matchOutcome)

// uriTranslation is one opaque prefix a provider hands over, the public page
// it is translated into, and the check its id has to pass. A prefix that
// matches and an id that fails is a refusal rather than a reason to try the
// next prefix, which is what keeps spotify:track:abc?x=1 from reaching a
// looser row below it.
//
// Tidal, Yandex Music and Qobuz have two prefixes each: the legacy provider
// URI and the plugin:// URI Cliamp v3 builds from an official provider
// plugin's opaque id. The plugin id is the authority segment, so the prefix is
// the allowlist and the id must still be bare decimal; Cliamp percent-escapes
// an id, but a numeric id needs no escaping, so an escaped one is refused.
type uriTranslation struct {
	prefix  string
	page    string
	validID func(string) bool
}

// matchURIs combines the URI translations owned by one provider.
func matchURIs(translations ...uriTranslation) matcher {
	return func(path string) (Target, matchOutcome) {
		for _, translation := range translations {
			id, found := strings.CutPrefix(path, translation.prefix)
			if !found {
				continue
			}
			if !translation.validID(id) {
				return Target{}, refused
			}
			return Target{
				Link:    Link{URL: fmt.Sprintf(translation.page, id)},
				HasLink: true,
			}, accepted
		}
		return Target{}, noMatch
	}
}

// isNumericID reports whether id is a bare decimal identifier, as Tidal,
// Yandex Music, Qobuz, and NetEase use. It is also what refuses the ":albumId"
// suffix a Yandex path can carry: client.plainID strips that from *like* ids
// and toPlaylistTracks never applies it, so a colon can reach the path, and a
// colon is not a digit.
func isNumericID(id string) bool {
	if id == "" {
		return false
	}
	for _, character := range id {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

// normaliseHost lowercases the host and drops a leading www. or m., mirroring
// the normalisation cliamp applies in playlist.IsYouTubeURL. Keep the two in
// step: a host this accepts and the player does not, or the reverse, is a
// difference nobody would look for.
func normaliseHost(host string) string {
	host = strings.ToLower(host)
	host = strings.TrimPrefix(host, "www.")
	host = strings.TrimPrefix(host, "m.")
	return host
}

// pageSpec is the page pass-through allowlist for one provider: the host whose
// page URL is itself the track's identity, the canonical host to publish, and
// the path segments that are one of the provider's own tabs or namespaces
// rather than a track. A segment count alone does not draw that line —
// soundcloud.com/<user>/tracks is a profile tab and is two segments too — so
// the reserved words do, which is how yt-dlp draws it as well.
type pageSpec struct {
	host           string
	canonicalHost  string
	reservedFirst  []string
	reservedSecond []string
}

// matchPage handles the pass-through mechanism. The published URL is built
// from the two validated segments rather than from the raw path, so a query, a
// fragment, a percent-encoding and a credential in the authority all have
// nowhere to sit. What it cannot construct is the segments themselves, which
// the provider chose — that is the whole of why this mechanism guarantees less
// than the two above it.
func matchPage(spec pageSpec) matcher {
	return func(path string) (Target, matchOutcome) {
		parsed, ok := PublishableHTTPS(path)
		if !ok {
			return Target{}, noMatch
		}
		host := normaliseHost(parsed.Hostname())
		if spec.host != host {
			return Target{}, noMatch
		}
		first, second, ok := pageSegments(parsed)
		if !ok {
			return Target{}, refused
		}
		if containsString(spec.reservedFirst, first) {
			return Target{}, refused
		}
		if containsString(spec.reservedSecond, second) {
			return Target{}, refused
		}
		return Target{
			Link: Link{
				URL: "https://" + spec.canonicalHost + "/" + first +
					"/" + second,
			},
			HasLink: true,
		}, accepted
	}
}

// pageSegments splits a page path into the two segments that identify a track.
// Exactly two is the rule, and it is what refuses a SoundCloud set —
// soundcloud.com/<user>/sets/<slug> — which the reserved-word check alone
// would not catch.
func pageSegments(parsed *url.URL) (first, second string, ok bool) {
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) != 2 {
		return "", "", false
	}
	if !isSlug(segments[0]) || !isSlug(segments[1]) {
		return "", "", false
	}
	return segments[0], segments[1], true
}

// isSlug reports whether segment is a bare path identifier. The charset is
// narrower than either provider's own, because this mechanism republishes a
// string the provider chose and the accept-list is therefore the whole
// guarantee. Path is the decoded path, so holding to a bare charset is also
// what refuses an escape: %20 would arrive as a space, and %2F as a separator.
// A dot is outside the charset, which is what keeps ".." out with it.
func isSlug(segment string) bool {
	if segment == "" {
		return false
	}
	for _, character := range segment {
		if isASCIIAlphanumeric(character) {
			continue
		}
		if character != '-' && character != '_' {
			return false
		}
	}
	return true
}

// containsString reports whether values holds wanted.
func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func isASCIIAlphanumeric(character rune) bool {
	switch {
	case character >= 'a' && character <= 'z':
		return true
	case character >= 'A' && character <= 'Z':
		return true
	case character >= '0' && character <= '9':
		return true
	}
	return false
}
