package main

// This file holds the playback state rules to the engine's contract: which
// source wins for each field, when a state is withheld, and the exact keys
// every state document carries.

import (
	"encoding/json"
	"math"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
)

type fakeSource struct {
	player playerState
	track  trackState
}

func (f *fakeSource) Player() (playerState, error) { return f.player, nil }
func (f *fakeSource) Track() (trackState, error)   { return f.track, nil }

func ptr[T any](value T) *T { return &value }

// A playback.state event carries the whole card, so it must win over the
// player even when the two disagree. Its title already matches its stream
// title, as Cliamp resolves both from the same ICY display.
func TestBuildStatePrefersEventFields(t *testing.T) {
	event := playbackEvent{
		Status:      ptr("playing"),
		Title:       ptr("Event Song"),
		Artist:      ptr("Event Artist"),
		Album:       ptr("Event Album"),
		Path:        ptr("/event/path.flac"),
		Year:        ptr(2024.0),
		Duration:    ptr(240.0),
		Position:    ptr(12.0),
		Stream:      ptr(true),
		StreamTitle: ptr("Event Song"),
		Live:        ptr(true),
	}
	source := &fakeSource{
		player: playerState{Status: "stopped", Duration: 1, Position: 2, StreamTitle: "Player Song"},
		track:  trackState{Title: "Player Title", Artist: "Player Artist"},
	}

	state, ok, err := buildState(event, source)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("withheld a state that carried a status")
	}
	want := playback.State{
		Status:        "playing",
		Title:         "Event Song",
		Artist:        "Event Artist",
		Album:         "Event Album",
		Path:          "/event/path.flac",
		StreamTitle:   "Event Song",
		Live:          true,
		Year:          2024,
		Duration:      240,
		Position:      12,
		Stream:        true,
		PluginVersion: pluginVersion,
	}
	if state != want {
		t.Fatalf("state = %+v, want %+v", state, want)
	}
}

// A track.change carries the track but no status and no position, so the
// missing half has to come from the player and must not be left at zero. Its
// raw title is replaced by the stream title, the same way Cliamp displays a
// live stream.
func TestBuildStateFallsBackWhenTheEventOmitsFields(t *testing.T) {
	event := playbackEvent{
		Title: ptr("Event Title"),
		Album: ptr("Event Album"),
	}
	source := &fakeSource{
		player: playerState{Status: "playing", Duration: 200, Position: 61, StreamTitle: "Player Song"},
		track: trackState{
			Title:  "Track",
			Artist: "Artist",
			Path:   "/music/track.flac",
			Year:   2020,
			Stream: true,
			Live:   true,
		},
	}

	state, ok, err := buildState(event, source)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("withheld a state the player could complete")
	}
	if state.Status != "playing" || state.Title != "Player Song" || state.Album != "Event Album" {
		t.Errorf("event fields did not win: %+v", state)
	}
	if state.Artist != "Artist" || state.Path != "/music/track.flac" {
		t.Errorf("track fields did not fill the gaps: %+v", state)
	}
	if state.Duration != 200 || state.Position != 61 {
		t.Errorf("player fields did not fill the gaps: %+v", state)
	}
	if state.Year != 2020 || !state.Stream {
		t.Errorf("track metadata did not fill the gaps: %+v", state)
	}
	if state.StreamTitle != "Player Song" {
		t.Errorf("stream title = %q; want the player's live metadata", state.StreamTitle)
	}
	if !state.Live {
		t.Errorf("state = %+v; want live from track.get", state)
	}
}

// A live stream's title is resolved the way Cliamp displays it, so a
// track.change with the raw station title and the player's ICY title agrees
// with the later playback.state event that already carries the split display.
func TestBuildStateAppliesStreamTitleDisplay(t *testing.T) {
	tests := []struct {
		name       string
		event      playbackEvent
		player     playerState
		track      trackState
		wantArtist string
		wantTitle  string
	}{
		{
			name:       "track change splits the ICY title",
			event:      playbackEvent{Status: ptr("playing"), Title: ptr("Radio One")},
			player:     playerState{StreamTitle: " Artist - Song "},
			track:      trackState{Stream: true, Live: true},
			wantArtist: "Artist",
			wantTitle:  "Song",
		},
		{
			name: "playback state already resolved stays the same",
			event: playbackEvent{
				Status: ptr("playing"), Title: ptr("Song"), Artist: ptr("Artist"),
				StreamTitle: ptr("Artist - Song"), Stream: ptr(true),
			},
			track:      trackState{Live: true},
			wantArtist: "Artist",
			wantTitle:  "Song",
		},
		{
			name:      "title without separator replaces the title",
			event:     playbackEvent{Status: ptr("playing"), Title: ptr("Radio One")},
			player:    playerState{StreamTitle: "Just a Song"},
			track:     trackState{Stream: true},
			wantTitle: "Just a Song",
		},
		{
			name:      "broken separator keeps the track title",
			event:     playbackEvent{Status: ptr("playing"), Title: ptr("Radio One")},
			player:    playerState{StreamTitle: "Artist - "},
			track:     trackState{Stream: true},
			wantTitle: "Radio One",
		},
		{
			name:      "non-stream ignores the stream title",
			event:     playbackEvent{Status: ptr("playing"), Title: ptr("Track")},
			player:    playerState{StreamTitle: "Artist - Song"},
			wantTitle: "Track",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			source := &fakeSource{player: test.player, track: test.track}
			state, ok, err := buildState(test.event, source)
			if err != nil || !ok {
				t.Fatalf("buildState() = %+v, %v, %v", state, ok, err)
			}
			if state.Artist != test.wantArtist || state.Title != test.wantTitle {
				t.Fatalf("artist/title = %q/%q; want %q/%q", state.Artist, state.Title, test.wantArtist, test.wantTitle)
			}
		})
	}
}

// An event's own cover wins over the track's, and a track.change that omits the
// field falls back to track.get. Cliamp fills a provider's cover on demand, so a
// track.change can precede the first value and only playback.state carries it.
func TestBuildStateCarriesAlbumArtFromEventOrTrack(t *testing.T) {
	const (
		eventArt = "https://i.scdn.co/image/event"
		trackArt = "https://i.scdn.co/image/track"
	)
	source := &fakeSource{
		player: playerState{Status: "playing"},
		track:  trackState{Title: "Track", AlbumArtURL: trackArt},
	}

	fromEvent, ok, err := buildState(playbackEvent{AlbumArtURL: ptr(eventArt)}, source)
	if err != nil || !ok {
		t.Fatalf("buildState() = %+v, %v", fromEvent, err)
	}
	if fromEvent.AlbumArtURL != eventArt {
		t.Errorf("AlbumArtURL = %q; want the event's cover", fromEvent.AlbumArtURL)
	}

	fromTrack, ok, err := buildState(playbackEvent{}, source)
	if err != nil || !ok {
		t.Fatalf("buildState() = %+v, %v", fromTrack, err)
	}
	if fromTrack.AlbumArtURL != trackArt {
		t.Errorf("AlbumArtURL = %q; want the track's cover", fromTrack.AlbumArtURL)
	}
}

// A data: URL holds the image itself, and forwarding it would copy that image
// into state parsed on every playback event. Discord cannot use either form,
// so both a data: URL and an oversized URL are reduced to empty; the artwork
// resolver covers the players that need it another way.
func TestBuildStateDropsUnpublishableAlbumArt(t *testing.T) {
	tests := []struct {
		name string
		art  string
		want string
	}{
		{"data URL", "data:image/png;base64,AAAA", ""},
		{"oversized", "https://i.scdn.co/image/" + strings.Repeat("x", maxAlbumArtURL), ""},
		{"empty", "", ""},
		{"file URL", "file:///home/user/.local/share/cliamp/art/a.jpg", "file:///home/user/.local/share/cliamp/art/a.jpg"},
		{"padded https URL", "  https://i.scdn.co/image/x  ", "https://i.scdn.co/image/x"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			source := &fakeSource{
				player: playerState{Status: "playing"},
				track:  trackState{Title: "Track", AlbumArtURL: test.art},
			}
			state, ok, err := buildState(playbackEvent{}, source)
			if err != nil || !ok {
				t.Fatalf("buildState() = %+v, %v", state, err)
			}
			if state.AlbumArtURL != test.want {
				t.Errorf("AlbumArtURL = %q; want %q", state.AlbumArtURL, test.want)
			}
		})
	}
}

// A status the player cannot answer would clear a card that is still
// playing, so it must be withheld rather than sent.
func TestBuildStateWithholdsWithoutStatus(t *testing.T) {
	source := &fakeSource{track: trackState{Title: "Track"}}

	state, ok, err := buildState(playbackEvent{}, source)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatalf("published a state with no status: %+v", state)
	}
}

// An event that carries an empty status is not the same as one that omits it:
// the event spoke, and what it said is unusable.
func TestBuildStateWithholdsForEmptyEventStatus(t *testing.T) {
	source := &fakeSource{player: playerState{Status: "playing"}}

	state, ok, err := buildState(playbackEvent{Status: ptr("")}, source)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatalf("published a state with an empty status: %+v", state)
	}
}

// Playback state uses whole seconds, and a fractional position must truncate
// rather than round up into the next second.
func TestWholeSecondsTruncatesAndRejectsNonFiniteValues(t *testing.T) {
	tests := []struct {
		name  string
		value float64
		want  int64
	}{
		{"fraction", 41.9, 41},
		{"whole", 42, 42},
		{"negative fraction", -1.2, -2},
		{"nan", math.NaN(), 0},
		{"positive infinity", math.Inf(1), 0},
		{"negative infinity", math.Inf(-1), 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := wholeSeconds(test.value); got != test.want {
				t.Fatalf("wholeSeconds(%v) = %d, want %d", test.value, got, test.want)
			}
		})
	}
}

// The persisted and diagnostic views read every field by name, so the state
// struct must keep marshalling all of them even when their value is empty.
func TestPlaybackStateMarshalsEveryField(t *testing.T) {
	data, err := json.Marshal(playback.State{})
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(object))
	for key := range object {
		got = append(got, key)
	}
	sort.Strings(got)
	want := []string{
		"album", "album_art_url", "artist", "duration", "live", "path",
		"plugin_version", "position", "status", "stream", "stream_title", "title", "year",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("state keys = %v, want %v", got, want)
	}
}
