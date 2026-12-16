package main

// This file holds the snapshot rules to the daemon's wire contract: which
// source wins for each field, when a snapshot is withheld, and the exact keys
// every published document carries.

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/discord"
)

type fakeSource struct {
	player playerState
	track  trackState
}

func (f *fakeSource) Player() (playerState, error) { return f.player, nil }
func (f *fakeSource) Track() (trackState, error)   { return f.track, nil }

func ptr[T any](value T) *T { return &value }

// A playback.state event carries the whole card, so it must win over the
// player even when the two disagree.
func TestBuildSnapshotPrefersEventFields(t *testing.T) {
	event := playbackEvent{
		Status:      ptr("playing"),
		Title:       ptr("Event Title"),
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

	snap, ok, err := buildSnapshot(event, "", source)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("withheld a snapshot that carried a status")
	}
	want := snapshot{
		Status:        "playing",
		Title:         "Event Title",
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
	if snap != want {
		t.Fatalf("snapshot = %+v, want %+v", snap, want)
	}
}

// A track.change carries the track but no status and no position, so the
// missing half has to come from the player and must not be left at zero.
func TestBuildSnapshotFallsBackWhenTheEventOmitsFields(t *testing.T) {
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

	snap, ok, err := buildSnapshot(event, "", source)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("withheld a snapshot the player could complete")
	}
	if snap.Status != "playing" || snap.Title != "Event Title" || snap.Album != "Event Album" {
		t.Errorf("event fields did not win: %+v", snap)
	}
	if snap.Artist != "Artist" || snap.Path != "/music/track.flac" {
		t.Errorf("track fields did not fill the gaps: %+v", snap)
	}
	if snap.Duration != 200 || snap.Position != 61 {
		t.Errorf("player fields did not fill the gaps: %+v", snap)
	}
	if snap.Year != 2020 || !snap.Stream {
		t.Errorf("track metadata did not fill the gaps: %+v", snap)
	}
	if snap.StreamTitle != "Player Song" {
		t.Errorf("stream title = %q; want the player's live metadata", snap.StreamTitle)
	}
	if !snap.Live {
		t.Errorf("snapshot = %+v; want live from track.get", snap)
	}
}

// An event's own cover wins over the track's, and a track.change that omits the
// field falls back to track.get. Cliamp fills a provider's cover on demand, so a
// track.change can precede the first value and only playback.state carries it.
func TestBuildSnapshotCarriesAlbumArtFromEventOrTrack(t *testing.T) {
	const (
		eventArt = "https://i.scdn.co/image/event"
		trackArt = "https://i.scdn.co/image/track"
	)
	source := &fakeSource{
		player: playerState{Status: "playing"},
		track:  trackState{Title: "Track", AlbumArtURL: trackArt},
	}

	fromEvent, ok, err := buildSnapshot(playbackEvent{AlbumArtURL: ptr(eventArt)}, "", source)
	if err != nil || !ok {
		t.Fatalf("buildSnapshot() = %+v, %v", fromEvent, err)
	}
	if fromEvent.AlbumArtURL != eventArt {
		t.Errorf("AlbumArtURL = %q; want the event's cover", fromEvent.AlbumArtURL)
	}

	fromTrack, ok, err := buildSnapshot(playbackEvent{}, "", source)
	if err != nil || !ok {
		t.Fatalf("buildSnapshot() = %+v, %v", fromTrack, err)
	}
	if fromTrack.AlbumArtURL != trackArt {
		t.Errorf("AlbumArtURL = %q; want the track's cover", fromTrack.AlbumArtURL)
	}
}

// A data: URL holds the image itself, and forwarding it would copy that image
// into a snapshot published once a second. The daemon cannot give Discord either
// form, so both a data: URL and an oversized URL are reduced to empty; the
// daemon's state.get fallback still covers the players that need it.
func TestBuildSnapshotDropsUnpublishableAlbumArt(t *testing.T) {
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
			snap, ok, err := buildSnapshot(playbackEvent{}, "", source)
			if err != nil || !ok {
				t.Fatalf("buildSnapshot() = %+v, %v", snap, err)
			}
			if snap.AlbumArtURL != test.want {
				t.Errorf("AlbumArtURL = %q; want %q", snap.AlbumArtURL, test.want)
			}
		})
	}
}

// A status the player cannot answer makes a snapshot destructive over a
// retained topic, so it must be withheld rather than sent.
func TestBuildSnapshotWithholdsWithoutStatus(t *testing.T) {
	source := &fakeSource{track: trackState{Title: "Track"}}

	snap, ok, err := buildSnapshot(playbackEvent{}, "", source)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatalf("published a snapshot with no status: %+v", snap)
	}
}

// An event that carries an empty status is not the same as one that omits it:
// the event spoke, and what it said is unusable.
func TestBuildSnapshotWithholdsForEmptyEventStatus(t *testing.T) {
	source := &fakeSource{player: playerState{Status: "playing"}}

	snap, ok, err := buildSnapshot(playbackEvent{Status: ptr("")}, "", source)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatalf("published a snapshot with an empty status: %+v", snap)
	}
}

// A quit forces stopped regardless of what the player still reports.
func TestBuildSnapshotForcedStatusWins(t *testing.T) {
	source := &fakeSource{
		player: playerState{Status: "playing", Duration: 200, Position: 42},
		track:  trackState{Title: "Track", Artist: "Artist", Path: "/music/track.flac"},
	}

	snap, ok, err := buildSnapshot(playbackEvent{}, "stopped", source)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("withheld a forced stopped snapshot")
	}
	if snap.Status != "stopped" {
		t.Errorf("status = %q, want stopped", snap.Status)
	}
	if snap.Title != "Track" || snap.Artist != "Artist" {
		t.Errorf("the forced status dropped the track: %+v", snap)
	}
}

// The daemon renders whole seconds, and a fractional position must truncate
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

func TestTrackName(t *testing.T) {
	tests := []struct {
		name string
		snap snapshot
		want string
	}{
		{"both halves", snapshot{Artist: "Artist", Title: "Track"}, "Artist - Track"},
		{"no artist", snapshot{Title: "Track"}, "Track"},
		{"no title", snapshot{Artist: "Artist"}, "Artist"},
		{"neither", snapshot{}, ""},
		{"both halves and album", snapshot{Artist: "Artist", Title: "Track", Album: "Record"}, "Artist - Track (Record)"},
		{"no artist with album", snapshot{Title: "Track", Album: "Record"}, "Track (Record)"},
		{"album only", snapshot{Album: "Record"}, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := trackName(test.snap); got != test.want {
				t.Fatalf("trackName(%+v) = %q, want %q", test.snap, got, test.want)
			}
		})
	}
}

// The daemon refuses a snapshot that omits any of these keys, so the struct
// must keep marshalling all of them even when their value is empty.
func TestSnapshotMarshalsEveryDaemonField(t *testing.T) {
	data, err := json.Marshal(snapshot{})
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
		t.Fatalf("snapshot keys = %v, want %v", got, want)
	}
}

// The manifest and the source must report one release, subscribe to exactly
// the events the handler answers, declare exactly the commands and keys the
// handler reads, request only the permissions those need, and declare the
// settings form the user edits. The IPC patterns come from the Discord
// endpoint list, so the manifest cannot grant less or more than the client can
// reach, and `http` covers the optional catalog requests.
func TestManifestMatchesTheGuest(t *testing.T) {
	data, err := os.ReadFile("plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		ABI         int               `json:"abi"`
		ID          string            `json:"id"`
		Version     string            `json:"version"`
		Events      []string          `json:"events"`
		Commands    []string          `json:"commands"`
		Permissions []string          `json:"permissions"`
		Keys        map[string]string `json:"keys"`
		Fields      []struct {
			Key    string `json:"key"`
			Label  string `json:"label"`
			Secret bool   `json:"secret"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.ABI != 1 {
		t.Errorf("manifest ABI = %d, want 1", manifest.ABI)
	}
	if manifest.ID != "discord-rpc" {
		t.Errorf("manifest ID = %q, want discord-rpc", manifest.ID)
	}
	if manifest.Version != pluginVersion {
		t.Errorf("manifest version = %q, want %q", manifest.Version, pluginVersion)
	}
	required := []string{"app.start", "track.change", "playback.state", "player.seek", "app.quit"}
	subscribed := make(map[string]bool, len(manifest.Events))
	for _, event := range manifest.Events {
		subscribed[event] = true
	}
	for _, event := range required {
		if !subscribed[event] {
			t.Errorf("manifest does not subscribe to %q", event)
		}
	}
	if len(manifest.Events) != len(required) {
		t.Errorf("manifest subscribes to %v, want exactly %v", manifest.Events, required)
	}
	wantPermissions := append([]string{"http", "keymap", "ui"}, discord.PermissionPatterns()...)
	sort.Strings(wantPermissions)
	permissions := append([]string(nil), manifest.Permissions...)
	sort.Strings(permissions)
	if !reflect.DeepEqual(permissions, wantPermissions) {
		t.Errorf("manifest permissions = %v, want %v", manifest.Permissions, wantPermissions)
	}
	wantKeys := map[string]bool{toggleKey: true, screenKey: true}
	if len(manifest.Keys) != len(wantKeys) {
		t.Errorf("manifest keys = %v, want exactly %v", manifest.Keys, wantKeys)
	}
	for key, description := range manifest.Keys {
		if !wantKeys[key] {
			t.Errorf("manifest binds %q, which the handler does not read", key)
		}
		if strings.TrimSpace(description) == "" {
			t.Errorf("key %q has no description", key)
		}
	}

	wantCommands := []string{"check", "status"}
	commands := append([]string(nil), manifest.Commands...)
	sort.Strings(commands)
	if !reflect.DeepEqual(commands, wantCommands) {
		t.Fatalf("manifest commands = %v, want %v", manifest.Commands, wantCommands)
	}
	diagnostics := &fakeDiagnosticsHost{snap: snapshot{Status: "playing"}, haveSnap: true}
	for _, name := range manifest.Commands {
		if _, handled, err := command("command."+name, diagnostics); !handled || err != nil {
			t.Errorf("manifest declares %q, but the handler does not answer it", name)
		}
	}

	wantFields := []string{"app_id", "lastfm_api_key", "large_image", "large_text"}
	if len(manifest.Fields) != len(wantFields) {
		t.Fatalf("manifest fields = %+v, want exactly %v", manifest.Fields, wantFields)
	}
	for index, field := range manifest.Fields {
		if field.Key != wantFields[index] {
			t.Errorf("field %d = %q, want %q", index, field.Key, wantFields[index])
		}
		if field.Label == "" {
			t.Errorf("field %q has no label", field.Key)
		}
		if field.Secret {
			t.Errorf("field %q is secret, but cliamp-rpcd reads config.toml only", field.Key)
		}
	}

	setupData, err := os.ReadFile("setup.json")
	if err != nil {
		t.Fatal(err)
	}
	var setup struct {
		Fields map[string]struct {
			Help   string `json:"help"`
			Secret *bool  `json:"secret"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(setupData, &setup); err != nil {
		t.Fatal(err)
	}
	if len(setup.Fields) != len(wantFields) {
		t.Errorf("setup fields = %v, want one help entry per manifest field", setup.Fields)
	}
	for _, key := range wantFields {
		entry, ok := setup.Fields[key]
		if !ok {
			t.Errorf("setup has no help for %q", key)
			continue
		}
		if strings.TrimSpace(entry.Help) == "" {
			t.Errorf("setup help for %q is empty", key)
		}
		if entry.Secret != nil && *entry.Secret {
			t.Errorf("setup marks %q secret, but the daemon fallback reads config.toml only", key)
		}
	}
}
