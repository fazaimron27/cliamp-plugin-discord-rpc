package presence_test

// This file tests the activity Build assembles from a playback snapshot: the
// fields it derives, the fallbacks it substitutes, the buttons it offers, and
// the truncation it applies before Discord receives the text.

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/playback"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/presence"
)

// A playing snapshot with album art produces a listening activity: the artist
// as state, the artwork as the large image, the timeline anchored on StartedAt,
// and the track and app buttons.
func TestPresenceBuildsPlayingActivity(t *testing.T) {
	state := playback.State{Status: "playing", Title: "Track", Artist: "Artist", Album: "Album", Duration: 240, Position: 30, StartedAt: 970}
	activity := presence.Build(state, presence.Options{LargeImage: "cliamp"}, "https://img/cover.jpg", presence.Links{}, time.Unix(2000, 0))
	if activity.State != "Artist" || activity.StatusDisplayType != 1 {
		t.Fatalf("artist display = %+v", activity)
	}
	if activity.Assets == nil || activity.Assets.LargeImage != "https://img/cover.jpg" {
		t.Fatalf("assets = %+v", activity.Assets)
	}
	if activity.Timestamps == nil || activity.Timestamps.Start != 970 || activity.Timestamps.End != 1210 {
		t.Fatalf("timestamps = %+v", activity.Timestamps)
	}
	if len(activity.Buttons) != 2 || activity.Buttons[0].Label != "Open in MusicBrainz" || activity.Buttons[0].URL != "https://musicbrainz.org/search?method=indexed&query=Artist+Track&type=recording" || activity.Buttons[1].Label != "Run Cliamp in your terminal" || activity.Buttons[1].URL != "https://www.cliamp.stream/" {
		t.Fatalf("buttons = %+v", activity.Buttons)
	}
}

// An artist or title that needs escaping is URL-encoded into the MusicBrainz
// search link rather than pasted raw.
func TestPresenceTrackButtonEncodesSearchQuery(t *testing.T) {
	state := playback.State{Status: "playing", Title: "Back in Black", Artist: "AC/DC", Duration: 255}
	activity := presence.Build(state, presence.Options{}, "", presence.Links{}, time.Unix(1000, 0))
	if len(activity.Buttons) == 0 {
		t.Fatalf("buttons = %+v", activity.Buttons)
	}
	if activity.Buttons[0].URL != "https://musicbrainz.org/search?method=indexed&query=AC%2FDC+Back+in+Black&type=recording" {
		t.Fatalf("track url = %q", activity.Buttons[0].URL)
	}
}

// An absent or blank artist and an absent title each leave no search to build,
// so the card carries only the app button. A stream is no longer in this list:
// whatever is playing has a name, and a name is enough for the search tier.
func TestPresenceOmitsTrackButtonWhenNotLinkable(t *testing.T) {
	cases := []struct {
		name  string
		state playback.State
	}{
		{"empty artist", playback.State{Status: "playing", Title: "Track"}},
		{"blank artist", playback.State{Status: "playing", Title: "Track", Artist: "   "}},
		{"empty title", playback.State{Status: "playing", Artist: "Artist"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			activity := presence.Build(testCase.state, presence.Options{}, "", presence.Links{}, time.Unix(1000, 0))
			if len(activity.Buttons) != 1 || activity.Buttons[0].Label != "Run Cliamp in your terminal" || activity.Buttons[0].URL != "https://www.cliamp.stream/" {
				t.Fatalf("buttons = %+v", activity.Buttons)
			}
		})
	}
}

// With no artwork and no artist, the activity falls back to the configured
// asset, omits the artist line rather than naming a placeholder, and still
// takes the album for the large image text.
func TestPresenceUsesFallbacks(t *testing.T) {
	state := playback.State{Status: "playing", Title: "Track", Album: "Album", Duration: 10, StartedAt: 1000}
	activity := presence.Build(state, presence.Options{LargeImage: "cliamp", LargeText: "Cliamp"}, "", presence.Links{}, time.Unix(1000, 0))
	if activity.State != "" || activity.StateURL != "" {
		t.Fatalf("artist line = %q at %q; want both omitted", activity.State, activity.StateURL)
	}
	if activity.Assets.LargeImage != "cliamp" || activity.Assets.LargeText != "Album" {
		t.Fatalf("assets = %+v", activity.Assets)
	}
}

// Discord renders large_text as a third row, so an album that only repeats the
// title would put the same words on the card twice. It is dropped, while an
// album that differs is still sent.
func TestPresenceOmitsAnAlbumThatRepeatsTheTitle(t *testing.T) {
	for _, album := range []string{"Track", "track", "  Track  "} {
		t.Run(album, func(t *testing.T) {
			state := playback.State{Status: "playing", Title: "Track", Artist: "Artist", Album: album}
			activity := presence.Build(state, presence.Options{}, "", presence.Links{}, time.Unix(1000, 0))
			if activity.Assets != nil && activity.Assets.LargeText != "" {
				t.Fatalf("album %q produced large_text %q; want it omitted", album, activity.Assets.LargeText)
			}
		})
	}

	state := playback.State{Status: "playing", Title: "Track", Artist: "Artist", Album: "Unleashed"}
	activity := presence.Build(state, presence.Options{}, "", presence.Links{}, time.Unix(1000, 0))
	if activity.Assets == nil || activity.Assets.LargeText != "Unleashed" {
		t.Fatalf("assets = %+v; want the differing album kept", activity.Assets)
	}
}

// A stream can carry nothing but its live metadata. That metadata is then the
// card's one line rather than a placeholder subtitle, and the empty artist must
// not be repeated underneath it. A live stream also has no end to count down
// to, so it gets no timeline even when the engine knows a duration.
func TestPresenceRendersALiveStreamFromItsMetadata(t *testing.T) {
	state := playback.State{
		Status: "playing", Stream: true, Live: true,
		StreamTitle: "Artist - Song", Duration: 300, Position: 12, StartedAt: 900,
	}
	activity := presence.Build(state, presence.Options{LargeImage: "cliamp", LargeText: "Cliamp"}, "", presence.Links{}, time.Unix(1000, 0))

	if activity.Details != "Artist - Song" {
		t.Errorf("details = %q; want the stream title", activity.Details)
	}
	if activity.State != "" {
		t.Errorf("state = %q; want it omitted rather than repeated", activity.State)
	}
	if activity.Assets == nil || activity.Assets.LargeText != "Artist - Song" {
		t.Errorf("assets = %+v; want the stream title as the hover text", activity.Assets)
	}
	if activity.Timestamps != nil {
		t.Errorf("timestamps = %+v; want none for a live stream", activity.Timestamps)
	}
}

// A radio station names the track in its row and the current song in its
// stream title, so the card puts the station in details and the song in state,
// the same way Cliamp's own now-playing pane does.
func TestPresenceUsesTheStreamTitleAsTheArtistLine(t *testing.T) {
	state := playback.State{
		Status: "playing", Stream: true, Live: true,
		Title: "Radio One", StreamTitle: "Artist - Song",
	}
	activity := presence.Build(state, presence.Options{}, "", presence.Links{}, time.Unix(1000, 0))

	if activity.Details != "Radio One" || activity.State != "Artist - Song" {
		t.Fatalf("activity = %+v; want the station and its song", activity)
	}
	if activity.Timestamps != nil {
		t.Fatalf("timestamps = %+v; want none for a live stream", activity.Timestamps)
	}
}

// A finite track still gets its timeline; only a live flag suppresses it, and
// a zero duration never produces one.
func TestPresenceTimelineNeedsADurationAndNoLiveFlag(t *testing.T) {
	tests := []struct {
		name  string
		state playback.State
		want  bool
	}{
		{"a finite track", playback.State{Status: "playing", Title: "Track", Duration: 200, StartedAt: 900}, true},
		{"no duration", playback.State{Status: "playing", Title: "Track"}, false},
		{"live with a duration", playback.State{Status: "playing", Title: "Track", Duration: 200, StartedAt: 900, Live: true}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			activity := presence.Build(test.state, presence.Options{}, "", presence.Links{}, time.Unix(1000, 0))
			if got := activity.Timestamps != nil; got != test.want {
				t.Fatalf("timestamps present = %v, want %v", got, test.want)
			}
		})
	}
}

// Details are capped at 48 runes and state at 40 for the expanded card, each
// ending in an ellipsis.
func TestPresenceTruncatesVisibleTextForExpandedCard(t *testing.T) {
	state := playback.State{
		Status: "playing",
		Title:  strings.Repeat("Long title ", 8),
		Artist: strings.Repeat("Artist ", 10),
	}
	activity := presence.Build(state, presence.Options{}, "", presence.Links{}, time.Now())

	if got := []rune(activity.Details); len(got) != 48 || string(got[45:]) != "..." {
		t.Fatalf("details = %q (%d runes)", activity.Details, len(got))
	}
	if got := []rune(activity.State); len(got) != 40 || string(got[37:]) != "..." {
		t.Fatalf("state = %q (%d runes)", activity.State, len(got))
	}
}

// Truncating multi-byte text must not cut a rune in half, so the result still
// decodes and still reaches the rune caps.
func TestPresenceTruncationPreservesUTF8(t *testing.T) {
	state := playback.State{Status: "playing", Title: strings.Repeat("界", 50), Artist: strings.Repeat("音", 42)}
	activity := presence.Build(state, presence.Options{}, "", presence.Links{}, time.Now())

	if !strings.HasSuffix(activity.Details, "...") || !strings.HasSuffix(activity.State, "...") {
		t.Fatalf("activity = %+v", activity)
	}
	if len([]rune(activity.Details)) != 48 || len([]rune(activity.State)) != 40 {
		t.Fatalf("details/state lengths = %d/%d", len([]rune(activity.Details)), len([]rune(activity.State)))
	}
}

// large_text is capped in bytes, and the cut has to land on a rune boundary:
// bytes that break a character mid-sequence are not text Discord will accept,
// so the field would be refused for being malformed rather than long.
//
// Nothing pinned that walk before. Every other album in this file is short
// enough to skip the cap entirely, which left the branch that does the walking
// unexercised — and it is the branch the byte cap exists for.
//
// Sixty three-byte characters is 180 bytes against a 128-byte cap, which puts
// the byte limit in the middle of a character and forces the walk back. A cap
// counted in runes would have kept all sixty, so the byte length is also what
// says which of the two caps this field is under.
func TestPresenceCapsAlbumTextOnARuneBoundary(t *testing.T) {
	album := strings.Repeat("界", 60)
	state := playback.State{Status: "playing", Title: "Track", Artist: "Artist", Album: album}
	activity := presence.Build(state, presence.Options{}, "https://example.test/art.png", presence.Links{}, time.Now())

	if activity.Assets == nil {
		t.Fatal("no assets were built; the artwork URL should still be published")
	}
	got := activity.Assets.LargeText
	if !utf8.ValidString(got) {
		t.Fatalf("large_text is not valid UTF-8: %q", got)
	}
	if len(got) > 128 {
		t.Fatalf("large_text is %d bytes; Discord's cap is 128", len(got))
	}
	if !strings.HasSuffix(got, "...") {
		t.Fatalf("large_text = %q; want it truncated", got)
	}
	if strings.ContainsRune(got, utf8.RuneError) {
		t.Fatalf("large_text = %q; the cut landed inside a character", got)
	}
}

// Discord rejects the entire activity when assets.large_text is shorter than two
// characters, so a one-character album is left out rather than sent and the card
// survives without that one field.
//
// The value is counted in runes because Discord counts characters. "∞" is one
// character and three bytes, so a byte-length check would pass it through and
// the payload would be refused.
func TestPresenceOmitsAlbumTextBelowDiscordsMinimum(t *testing.T) {
	for _, album := range []string{"∞", "🎵"} {
		t.Run(album, func(t *testing.T) {
			state := playback.State{Status: "playing", Title: "Track", Artist: "Artist", Album: album}
			activity := presence.Build(state, presence.Options{LargeImage: "cliamp", LargeText: "Cliamp"}, "", presence.Links{}, time.Now())

			if activity.Assets == nil {
				t.Fatalf("album %q produced no assets; the artwork should still be published", album)
			}
			if activity.Assets.LargeText != "" {
				t.Fatalf("large_text = %q (%d runes); want it omitted, because Discord refuses a one-character value",
					activity.Assets.LargeText, len([]rune(activity.Assets.LargeText)))
			}
			if activity.Assets.LargeImage != "cliamp" {
				t.Fatalf("large_image = %q; want the artwork kept", activity.Assets.LargeImage)
			}
		})
	}
}

// The same floor applies to the two fields beside the artwork, so a
// one-character title or artist is omitted rather than sent.
//
// Omitted, not blanked: an empty value is still a value on the wire and could be
// refused in its own right, which would trade one rejection for another, so the
// payload drops the key instead.
func TestPresenceOmitsTitleAndArtistBelowDiscordsMinimum(t *testing.T) {
	state := playback.State{Status: "playing", Title: "A", Artist: "∞", Album: "Album"}
	activity := presence.Build(state, presence.Options{LargeImage: "cliamp", LargeText: "Cliamp"}, "", presence.Links{}, time.Now())

	if activity.Details != "" {
		t.Fatalf("details = %q; want a one-character title omitted", activity.Details)
	}
	if activity.State != "" {
		t.Fatalf("state = %q; want a one-character artist omitted", activity.State)
	}

	data, err := json.Marshal(activity)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"details", "state"} {
		if _, present := payload[field]; present {
			t.Errorf("payload carries %s with nothing to put in it: %s", field, data)
		}
	}
}

// Two characters is the floor, not a threshold to clear by a margin, so a value
// of exactly two is published unchanged. The album differs from the title so
// that the dedupe leaves it in place.
func TestPresenceKeepsFieldsAtDiscordsMinimum(t *testing.T) {
	state := playback.State{Status: "playing", Title: "EP", Artist: "EP", Album: "LP"}
	activity := presence.Build(state, presence.Options{LargeImage: "cliamp", LargeText: "Cliamp"}, "", presence.Links{}, time.Now())

	if activity.Details != "EP" || activity.State != "EP" {
		t.Fatalf("details/state = %q/%q; want both kept at two characters", activity.Details, activity.State)
	}
	if activity.Assets == nil || activity.Assets.LargeText != "LP" {
		t.Fatalf("assets = %+v; want large_text kept at two characters", activity.Assets)
	}
}

// The marshalled payload carries the public track metadata and both button
// labels, and never the local path or the plugin's own links.
func TestPresencePayloadContainsOnlyPublicTrackMetadata(t *testing.T) {
	state := playback.State{Status: "playing", Title: "Track", Artist: "Artist"}
	data, err := json.Marshal(presence.Build(state, presence.Options{}, "", presence.Links{}, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "path") || strings.Contains(string(data), "View Plugin") || strings.Contains(string(data), "github.com") || !strings.Contains(string(data), "Run Cliamp in your terminal") || !strings.Contains(string(data), "Open in MusicBrainz") {
		t.Fatalf("unexpected activity payload: %s", data)
	}
}

// A provider track links the card to the service it is playing from, and names
// that service on the button. The title, the artwork and the button all open
// the same page; the artist gets the provider's artist search, because no
// artist id exists anywhere in the pipeline to build an exact page from.
func TestPresenceLinksAProviderTrackToItsOwnService(t *testing.T) {
	state := playback.State{
		Status: "playing", Title: "Track", Artist: "Artist",
		Path: "spotify:track:4uLU6hMCjMI75M1A2tKUQC",
	}
	links := presence.Links{
		Provider:        "Spotify",
		ProviderURL:     "https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC",
		ArtistSearchURL: "https://open.spotify.com/search/Artist",
	}
	activity := presence.Build(state, presence.Options{}, "https://img/cover.jpg", links, time.Unix(1000, 0))

	if activity.DetailsURL != links.ProviderURL {
		t.Errorf("DetailsURL = %q; want the provider track page", activity.DetailsURL)
	}
	if activity.Assets == nil || activity.Assets.LargeURL != links.ProviderURL {
		t.Errorf("assets = %+v; want large_url set to the provider track page", activity.Assets)
	}
	if activity.StateURL != links.ArtistSearchURL {
		t.Errorf("StateURL = %q; want the provider artist search", activity.StateURL)
	}
	if len(activity.Buttons) != 2 || activity.Buttons[0].Label != "Open in Spotify" || activity.Buttons[0].URL != links.ProviderURL {
		t.Errorf("buttons = %+v; want Open in Spotify first", activity.Buttons)
	}
}

// With no provider link derived from the path, the Last.fm pages carry the
// card. They come out of the same track.getInfo response that supplied the
// artwork, so they cost no request the artwork did not already make.
func TestPresenceFallsBackToTheLastFmPages(t *testing.T) {
	state := playback.State{Status: "playing", Title: "Track", Artist: "Artist"}
	links := presence.Links{
		TrackURL:  "https://www.last.fm/music/Artist/_/Track",
		ArtistURL: "https://www.last.fm/music/Artist",
	}
	activity := presence.Build(state, presence.Options{}, "https://img/cover.jpg", links, time.Unix(1000, 0))

	if activity.DetailsURL != links.TrackURL {
		t.Errorf("DetailsURL = %q; want the Last.fm track page", activity.DetailsURL)
	}
	if activity.Assets == nil || activity.Assets.LargeURL != links.TrackURL {
		t.Errorf("assets = %+v; want large_url set to the Last.fm track page", activity.Assets)
	}
	if activity.StateURL != links.ArtistURL {
		t.Errorf("StateURL = %q; want the Last.fm artist page", activity.StateURL)
	}
	if len(activity.Buttons) != 2 || activity.Buttons[0].Label != "Open in Last.fm" || activity.Buttons[0].URL != links.TrackURL {
		t.Errorf("buttons = %+v; want the Last.fm track page", activity.Buttons)
	}
}

// The artist follows the track's destination wherever it can. A provider link
// is the service the listener is actually playing from, so its search outranks
// the exact catalog artist page: a card whose button reads "Open in Spotify"
// and whose artist opens Last.fm is pointing two ways at once. The catalog page
// takes over for the tracks no provider claims, and the MusicBrainz search
// covers everything else — so every tier but the last needs neither a key nor
// an id, and the artist stays linkable in more cases than the track is.
func TestPresenceArtistLinkPrecedence(t *testing.T) {
	cases := []struct {
		name  string
		state playback.State
		links presence.Links
		want  string
	}{
		{
			name:  "the provider search wins over the exact Last.fm artist page",
			state: playback.State{Status: "playing", Artist: "Artist"},
			links: presence.Links{
				Provider:        "Spotify",
				ArtistSearchURL: "https://open.spotify.com/search/Artist",
				ArtistURL:       "https://www.last.fm/music/Artist",
			},
			want: "https://open.spotify.com/search/Artist",
		},
		{
			name:  "the exact Last.fm artist page is used when no provider link was derived",
			state: playback.State{Status: "playing", Artist: "Artist"},
			links: presence.Links{ArtistURL: "https://www.last.fm/music/Artist"},
			want:  "https://www.last.fm/music/Artist",
		},
		{
			name:  "the MusicBrainz search is the final fallback",
			state: playback.State{Status: "playing", Artist: "AC/DC"},
			links: presence.Links{},
			want:  "https://musicbrainz.org/search?method=indexed&query=AC%2FDC&type=artist",
		},
		{
			name:  "a stream links its artist too",
			state: playback.State{Status: "playing", Artist: "Artist", Stream: true},
			links: presence.Links{},
			want:  "https://musicbrainz.org/search?method=indexed&query=Artist&type=artist",
		},
		{
			name:  "an empty artist has nothing to search for",
			state: playback.State{Status: "playing", Artist: "   "},
			links: presence.Links{},
			want:  "",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			activity := presence.Build(testCase.state, presence.Options{}, "", testCase.links, time.Unix(1000, 0))
			if activity.StateURL != testCase.want {
				t.Errorf("StateURL = %q; want %q", activity.StateURL, testCase.want)
			}
		})
	}
}

// YouTube arrives flagged as a stream because it plays through yt-dlp, and the
// stream short-circuit exists because live radio has no stable track identity.
// A watch URL is a stable identity — steadier than a search query — so a
// derived provider link has to override that flag, or a whole provider is
// excluded from linking.
func TestPresenceLinksAStreamWhenThePathIdentifiesTheTrack(t *testing.T) {
	state := playback.State{
		Status: "playing", Title: "Track", Artist: "Artist", Stream: true,
		Path: "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
	}
	links := presence.Links{
		Provider:    "YouTube",
		ProviderURL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
	}
	activity := presence.Build(state, presence.Options{}, "", links, time.Unix(1000, 0))

	if len(activity.Buttons) != 2 || activity.Buttons[0].Label != "Open in YouTube" || activity.Buttons[0].URL != links.ProviderURL {
		t.Fatalf("buttons = %+v; want Open in YouTube first", activity.Buttons)
	}
	if activity.DetailsURL != links.ProviderURL {
		t.Errorf("DetailsURL = %q; want the video", activity.DetailsURL)
	}
}

// The stream guard covers the search tier only, so whether a stream gets a
// track button must not depend on the unrelated question of whether a Last.fm
// key is configured. Whatever is playing has a name, and the search works from
// a name alone — so a stream gets the button with no key exactly as it does
// with one, and the card reads the same either way.
func TestPresenceLinksAKeylessStreamToASearch(t *testing.T) {
	state := playback.State{Status: "playing", Title: "Track", Artist: "Artist", Stream: true}
	activity := presence.Build(state, presence.Options{}, "", presence.Links{}, time.Unix(1000, 0))

	if len(activity.Buttons) != 2 {
		t.Fatalf("buttons = %+v; want a track button beside the app one", activity.Buttons)
	}
	if activity.Buttons[0].Label != "Open in MusicBrainz" || activity.Buttons[0].URL != "https://musicbrainz.org/search?method=indexed&query=Artist+Track&type=recording" {
		t.Errorf("buttons[0] = %+v; want the MusicBrainz search", activity.Buttons[0])
	}
}

// The button names the catalog whose page it opens. A MusicBrainz recording
// page must not be labelled Last.fm: the reader cannot tell from the card that
// the word is wrong, and would expect the site they land on to be the one
// named.
func TestPresenceNamesTheCatalogOnTheTrackButton(t *testing.T) {
	cases := []struct {
		name  string
		links presence.Links
		want  string
	}{
		{
			name:  "a MusicBrainz page is named MusicBrainz",
			links: presence.Links{TrackURL: "https://musicbrainz.org/recording/1b022e01-4da6-387b-8658-8678046e4cef", Source: "MusicBrainz"},
			want:  "Open in MusicBrainz",
		},
		{
			name:  "a Last.fm page is named Last.fm",
			links: presence.Links{TrackURL: "https://www.last.fm/music/Artist/_/Track", Source: "Last.fm"},
			want:  "Open in Last.fm",
		},
		{
			name:  "an unnamed page reads as Last.fm",
			links: presence.Links{TrackURL: "https://www.last.fm/music/Artist/_/Track"},
			want:  "Open in Last.fm",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			state := playback.State{Status: "playing", Title: "Track", Artist: "Artist"}
			activity := presence.Build(state, presence.Options{}, "", testCase.links, time.Unix(1000, 0))
			if len(activity.Buttons) == 0 || activity.Buttons[0].Label != testCase.want {
				t.Fatalf("buttons = %+v; want %q first", activity.Buttons, testCase.want)
			}
			if activity.Buttons[0].URL != testCase.links.TrackURL {
				t.Fatalf("button url = %q; want %q", activity.Buttons[0].URL, testCase.links.TrackURL)
			}
		})
	}
}

// The artwork links to the track page whenever one is known, whether the image
// beside it is the track's own art or the fallback asset. The rule that decides
// this cannot be "is there album art": with no Last.fm key there never is, which
// would leave the artwork inert on a Spotify track whose page the daemon knows
// and on every track Last.fm has no image for.
func TestPresenceLinksTheArtworkEvenWithoutAlbumArt(t *testing.T) {
	state := playback.State{
		Status: "playing", Title: "Track", Artist: "Artist", Album: "Album",
		Path: "spotify:track:4uLU6hMCjMI75M1A2tKUQC",
	}
	links := presence.Links{
		Provider:    "Spotify",
		ProviderURL: "https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC",
	}
	activity := presence.Build(state, presence.Options{LargeImage: "cliamp"}, "", links, time.Unix(1000, 0))

	if activity.Assets == nil || activity.Assets.LargeImage != "cliamp" {
		t.Fatalf("assets = %+v; want the fallback asset", activity.Assets)
	}
	if activity.Assets.LargeURL != links.ProviderURL {
		t.Errorf("assets.LargeURL = %q; want %q", activity.Assets.LargeURL, links.ProviderURL)
	}
}

// Discord validates these fields for URI syntax alone and rejects the whole
// activity when one is malformed, so a field with nothing to point at has to be
// omitted rather than blanked.
func TestPresenceOmitsAbsentLinkFieldsRatherThanSendingEmptyOnes(t *testing.T) {
	state := playback.State{Status: "playing", Title: "Track", Artist: "   ", Stream: true}
	data, err := json.Marshal(presence.Build(state, presence.Options{}, "https://img/cover.jpg", presence.Links{}, time.Unix(1000, 0)))
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"details_url", "state_url", "large_url"} {
		if strings.Contains(string(data), field) {
			t.Errorf("payload carries %s with no link to point it at: %s", field, data)
		}
	}
	if !strings.Contains(string(data), "large_image") {
		t.Errorf("payload dropped the artwork along with the links: %s", data)
	}
}
