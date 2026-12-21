package provider

// This file owns everything Bilibili-specific: the accepted video hosts, the
// BV identifier shape and length, the optional multipart part number, and the
// canonical video page rebuilt from those validated parts. Its artist link is
// catalog-only because no provider search route has been confirmed.

import (
	"net/url"
	"strconv"
	"strings"
)

const (
	bilibiliName          = "Bilibili"
	bilibiliHost          = "bilibili.com"
	bilibiliVideoRoute    = "/video/"
	bilibiliBVLength      = 12
	bilibiliCanonicalPage = "https://www.bilibili.com/video/"
)

var bilibiliDefinition = Definition{
	ID:              Bilibili,
	Name:            bilibiliName,
	Category:        CategoryStreaming,
	Status:          StatusLinkable,
	RouteLessReason: routeLessReason,
	match:           matchBilibili(),
}

// matchBilibili handles the URL rebuild mechanism for Bilibili. yt-dlp keeps
// the public video page in the path, including www, bare, and m hosts and a
// lowercase "bv" prefix; the published URL is always reconstructed on the
// canonical host with a normalized BV id and only a validated multipart part.
func matchBilibili() matcher {
	return func(path string) (Target, matchOutcome) {
		parsed, ok := PublishableHTTPS(path)
		if !ok {
			return Target{}, noMatch
		}
		if normaliseHost(parsed.Hostname()) != bilibiliHost {
			return Target{}, noMatch
		}
		id, ok := bilibiliVideoID(parsed)
		if !ok {
			return Target{}, refused
		}
		part, ok := bilibiliPart(parsed)
		if !ok {
			return Target{}, refused
		}
		page := bilibiliCanonicalPage + id
		if part != "" {
			page += "?p=" + part
		}
		return Target{
			Link:    Link{URL: page},
			HasLink: true,
		}, accepted
	}
}

// bilibiliVideoID extracts the BV id from the one video route the plugin
// accepts. A trailing slash is allowed because yt-dlp preserves it, but every
// other path shape, including legacy av ids, festival pages, and extra
// segments, is refused.
func bilibiliVideoID(parsed *url.URL) (string, bool) {
	path := strings.TrimSuffix(parsed.Path, "/")
	if !strings.HasPrefix(path, bilibiliVideoRoute) {
		return "", false
	}
	raw := strings.TrimPrefix(path, bilibiliVideoRoute)
	if strings.Contains(raw, "/") || len(raw) != bilibiliBVLength {
		return "", false
	}
	if !isBilibiliPrefix(raw[:2]) {
		return "", false
	}
	body := raw[2:]
	if !isBilibiliIDBody(body) {
		return "", false
	}
	return "BV" + body, true
}

// isBilibiliPrefix reports whether prefix is the two-letter BV marker in any
// case yt-dlp accepts. The published form is always uppercase.
func isBilibiliPrefix(prefix string) bool {
	if len(prefix) != 2 {
		return false
	}
	return (prefix[0] == 'B' || prefix[0] == 'b') &&
		(prefix[1] == 'V' || prefix[1] == 'v')
}

// isBilibiliIDBody reports whether body is the ten-character Base58 suffix of
// a BV id. Base58 excludes 0, O, I, and l, so those lookalikes are refused.
func isBilibiliIDBody(body string) bool {
	if len(body) != bilibiliBVLength-2 {
		return false
	}
	for _, character := range body {
		switch {
		case character >= '1' && character <= '9':
			continue
		case character >= 'A' && character <= 'Z':
			if character == 'I' || character == 'O' {
				return false
			}
			continue
		case character >= 'a' && character <= 'z':
			if character == 'l' {
				return false
			}
			continue
		default:
			return false
		}
	}
	return true
}

// bilibiliPart reads the optional multipart part from the query. Only a single
// positive decimal p is accepted; it is canonicalized to its numeric form.
// Every other query parameter and any fragment are dropped by the rebuild.
func bilibiliPart(parsed *url.URL) (string, bool) {
	query, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		return "", false
	}
	values, present := query["p"]
	if !present {
		return "", true
	}
	if len(values) != 1 || !isNumericID(values[0]) {
		return "", false
	}
	part, err := strconv.Atoi(values[0])
	if err != nil || part < 1 {
		return "", false
	}
	return strconv.Itoa(part), true
}
