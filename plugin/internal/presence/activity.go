// Package presence derives Discord activity payloads from playback state.
package presence

// This file is the presence payload. The Activity envelope and the Assets,
// Timestamps, and Button structs beneath it mirror the SET_ACTIVITY object
// Discord accepts, and Build fills them from playback state: the truncated
// text, the fallback asset, the buttons, and the timeline anchor.

import (
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
)

const (
	activityTypeListening = 2
	// statusDisplayState is the State status display type. The state field
	// carries the artist, so the member-list line reads "Listening to
	// Skillet", which is what the official Spotify activity does. Name (0)
	// would show the application instead, and Details (2) the track title.
	statusDisplayState = 1
	// statusDisplayDetails shows the details field in the member list. A
	// station-only live stream has no artist, so it uses the station title
	// there instead of the generic Live Radio state line.
	statusDisplayDetails = 2
	maxFieldBytes        = 128
	maxDetailsRunes      = 48
	maxStateRunes        = 40

	// minFieldRunes is Discord's floor for the text on an activity. Details,
	// state and the large-image hover text are each refused below two
	// characters, and a refused field refuses the whole activity -- so a value
	// this short is left out of the payload rather than sent.
	//
	// Counted in runes because Discord counts characters rather than bytes. "∞"
	// is one character and three bytes, so a byte-length check would let it
	// through to be rejected.
	minFieldRunes = 2

	getCliampLabel = "Run Cliamp in your terminal"
	getCliampURL   = "https://www.cliamp.stream/"

	// liveRadioLabel is the state line for a live radio station that sends no
	// song metadata. Discord renders both state and assets.large_text as
	// separate lines, so the fallback large_text is suppressed for this case
	// instead of repeating the label or showing the configured app name.
	liveRadioLabel = "Live Radio"

	// musicBrainzSearch is the public search page used for the artist fallback
	// link when no provider search or exact catalog page exists.
	musicBrainzSearch = "https://musicbrainz.org/search"
)

var getCliampButton = Button{Label: getCliampLabel, URL: getCliampURL}

// Options controls the static card fields: the fallback asset shown when
// artwork is unavailable and the optional user-configured first button.
type Options struct {
	LargeImage string
	LargeText  string
	CTA        Button
}

// Links are the public URLs a state resolves to, gathered so the payload
// builder only has to place them.
//
// An empty field is the absence of a link, not a link to nowhere: the field it
// would fill is left out of the payload entirely. Discord validates these
// fields for URI syntax alone and rejects the whole activity when one is
// malformed, so a value that is not known to be a URL must never be sent.
type Links struct {
	// ProviderURL is the playback path's own service page for the track.
	ProviderURL string
	// ArtistSearchURL is that service's artist search for this artist's name.
	// No artist ID exists anywhere in the pipeline, so a provider track can
	// offer a search but never an exact artist page.
	ArtistSearchURL string
	// TrackURL and ArtistURL are the pages a catalog reported for the track and
	// its artist. They arrive with the artwork, so they cost no extra request.
	TrackURL  string
	ArtistURL string
}

// Key renders the links for comparison, so that a change to any one of them
// republishes the card.
//
// It exists because the provider link is derived from the playback path, and
// PresenceKey deliberately excludes the path: without a key that covers the
// derived URLs, a change that altered only the path would leave the previous
// provider's link on the card.
func (l Links) Key() string {
	return strings.Join([]string{l.ProviderURL, l.ArtistSearchURL, l.TrackURL, l.ArtistURL}, "\x00")
}

// Activity is the SET_ACTIVITY payload sent to Discord.
type Activity struct {
	Type              int         `json:"type"`
	Details           string      `json:"details,omitempty"`
	State             string      `json:"state,omitempty"`
	DetailsURL        string      `json:"details_url,omitempty"`
	StateURL          string      `json:"state_url,omitempty"`
	StatusDisplayType int         `json:"status_display_type"`
	Instance          bool        `json:"instance"`
	Assets            *Assets     `json:"assets,omitempty"`
	Timestamps        *Timestamps `json:"timestamps,omitempty"`
	Buttons           []Button    `json:"buttons,omitempty"`
}

// buttons returns the CTA pair for options: the configured custom button when
// it is complete and valid, then the app link. Discord renders at most two
// buttons. An invalid custom button is omitted rather than sent, because
// Discord refuses the entire activity for a malformed button; the engine
// validates and logs the same error when it is constructed.
func buttons(options Options) []Button {
	if cta, err := NewCTA(options.CTA.Label, options.CTA.URL); err == nil && cta.URL != "" {
		return []Button{cta, getCliampButton}
	}
	return []Button{getCliampButton}
}

// musicBrainzSearchPage builds a search URL for one of the catalog's entity
// types. method=indexed is the site's default; it is written out so the link
// keeps working if that default changes.
func musicBrainzSearchPage(kind, query string) string {
	values := url.Values{}
	values.Set("query", query)
	values.Set("type", kind)
	values.Set("method", "indexed")
	return musicBrainzSearch + "?" + values.Encode()
}

// trackPage is the exact page for the track, which is what the title and the
// artwork link to: the provider's own when the path yielded one, otherwise the
// catalog's track page.
//
// A search page is not a link on the title, so this is empty when neither
// exists.
func trackPage(links Links) string {
	if links.ProviderURL != "" {
		return links.ProviderURL
	}
	return links.TrackURL
}

// artistPage is the artist link, by a precedence of its own: the provider's
// own search first, then the exact catalog artist page, then the MusicBrainz
// search.
//
// The provider outranks the exact page on purpose. A provider link means the
// listener is playing from that service, and its search is the page they can do
// something with; the catalog artist page is the better link only for a track
// no provider claims. Ordering this the other way would put the artist on
// Last.fm whenever the key was configured, which is nearly always, leaving the
// provider tier to run for almost nobody — and pointing the artist somewhere
// other than the title and the artwork beside it.
//
// Only the first tier needs an id, and no artist id exists anywhere in the
// pipeline, so the artist is linkable in more cases than the track is: the
// provider search and the MusicBrainz search need neither a key nor an id.
func artistPage(s playback.State, links Links) string {
	name := strings.TrimSpace(s.Artist)
	if name == "" {
		return ""
	}
	if links.ArtistSearchURL != "" {
		return links.ArtistSearchURL
	}
	if links.ArtistURL != "" {
		return links.ArtistURL
	}
	return musicBrainzSearchPage("artist", name)
}

// Assets is the payload's asset object: the image Discord shows on the card
// and the text that appears when it is hovered. Build fills it with resolved
// album art, or with the configured fallback asset.
type Assets struct {
	LargeImage string `json:"large_image,omitempty"`
	LargeText  string `json:"large_text,omitempty"`
	LargeURL   string `json:"large_url,omitempty"`
}

// Timestamps is the payload's timeline object, in Unix seconds. Discord
// advances the bar between updates, so the plugin sends the two endpoints
// rather than republishing a position.
type Timestamps struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
}

// Button is one link button on the card. Discord renders at most two, which is
// the limit buttons builds its pair against, and caps a label at 32 characters
// and a URL at 512 characters.
type Button struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

// albumTooltip is the text the card's third row carries: the album, or the
// live stream title when no album is known.
//
// Discord renders large_text as a third row, so an album that only repeats the
// title is left out rather than printed twice. Both sides are trimmed and the
// comparison ignores case, because a tag reading "Lift Me Up" under a title of
// "Lift Me Up" is the same words to the reader.
func albumTooltip(album, title, streamTitle string) string {
	album = strings.TrimSpace(album)
	if album == "" {
		return streamTitle
	}
	if strings.EqualFold(album, strings.TrimSpace(title)) {
		return ""
	}
	return album
}

// Build creates a Listening activity. StartedAt is derived from the plugin
// event timestamp and playback position, so ordinary state updates preserve the
// progress timeline while seeks and resumes establish a new anchor.
//
// A stream's live metadata can supply either visible line. It becomes details
// when the track names no title, and it becomes the artist line when the track
// names no artist; it is never repeated, so a station that sends one string for
// both fills one line rather than two. A station-only live stream with neither
// an artist nor stream metadata shows "Live Radio" as its state and omits the
// fallback large_text, because Discord renders state and large_text as
// separate lines. A live stream gets no timeline, because there is no end to
// count down to even when the engine reports a buffered window as a duration.
func Build(s playback.State, options Options, artworkURL string, links Links, now time.Time) *Activity {
	details := strings.TrimSpace(s.Title)
	streamTitle := ""
	if s.Stream {
		streamTitle = strings.TrimSpace(s.StreamTitle)
	}
	if details == "" {
		details = streamTitle
	}

	artist := strings.TrimSpace(s.Artist)
	if artist == "" && streamTitle != "" && streamTitle != details {
		artist = streamTitle
	}
	liveRadio := s.Stream && s.Live && artist == "" && streamTitle == ""
	if liveRadio {
		artist = liveRadioLabel
	}

	track := trackPage(links)
	statusDisplay := statusDisplayState
	if liveRadio {
		statusDisplay = statusDisplayDetails
	}
	activity := &Activity{
		Type:              activityTypeListening,
		Details:           truncateRunes(details, maxDetailsRunes),
		State:             truncateRunes(artist, maxStateRunes),
		DetailsURL:        track,
		StateURL:          artistPage(s, links),
		StatusDisplayType: statusDisplay,
		Buttons:           buttons(options),
	}

	tooltip := albumTooltip(s.Album, s.Title, streamTitle)
	if artworkURL != "" {
		activity.Assets = &Assets{LargeImage: artworkURL, LargeText: truncateBytes(tooltip, maxFieldBytes), LargeURL: track}
	} else if options.LargeImage != "" || tooltip != "" {
		text := options.LargeText
		if tooltip != "" {
			text = tooltip
		} else if liveRadio {
			text = ""
		}
		activity.Assets = &Assets{LargeImage: options.LargeImage, LargeText: truncateBytes(text, maxFieldBytes), LargeURL: track}
	}

	if s.Status == "playing" && s.Duration > 0 && !s.Live {
		start := s.StartedAt
		if start <= 0 {
			position := min(max(s.Position, 0), s.Duration)
			start = now.Unix() - position
		}
		activity.Timestamps = &Timestamps{Start: start, End: start + s.Duration}
	}
	return activity
}

// truncateRunes caps a text field at maxRunes, keeping anything already
// shorter. A value below Discord's floor is dropped outright.
func truncateRunes(value string, maxRunes int) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) < minFieldRunes {
		return ""
	}
	if len(runes) <= maxRunes {
		return value
	}
	return string(runes[:maxRunes-3]) + "..."
}

// truncateBytes caps a text field at maxBytes on a rune boundary, keeping
// anything already shorter. A value below Discord's floor is dropped outright.
//
// The cap is in bytes because Discord's is: assets.large_text is limited by the
// size of the field on the wire, not by how many characters it draws, so a
// value built from multi-byte characters gives up characters to fit. Walking
// back to a rune boundary is what keeps the result decodable — a cut at an
// arbitrary byte offset can land inside a character, and the payload would then
// be refused for being malformed rather than simply long.
//
// Neither name in this pair is the default. truncateRunes caps the fields
// Discord limits by character count, and which cap a field falls under is a
// property of the field, so the caller has to know which one it needs.
func truncateBytes(value string, maxBytes int) string {
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) < minFieldRunes {
		return ""
	}
	if len(value) <= maxBytes {
		return value
	}
	limit := maxBytes - 3
	for limit > 0 && !utf8.RuneStart(value[limit]) {
		limit--
	}
	if limit == 0 {
		return "..."
	}
	return value[:limit] + "..."
}
