// Package playback validates playback snapshots published by the Cliamp plugin.
package playback

// This file holds the playback snapshot both halves of the project agree on.
// State's fields and JSON tags are the wire contract the WebAssembly plugin
// publishes to and the daemon accepts; Validate rejects payloads outside it, and
// IsPlaying, TrackKey, and PresenceKey derive the three values the rest of the
// daemon asks a snapshot for.

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

const maxPlaybackSeconds = int64(365 * 24 * time.Hour / time.Second)

// State is the retained playback snapshot published over Cliamp IPC.
type State struct {
	Status string `json:"status"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Album  string `json:"album"`
	Path   string `json:"path"`
	// AlbumArtURL is the cover Cliamp reported for the track. It is optional:
	// older plugins omit it, and a plugin that has no cover leaves it empty.
	// Only an HTTPS URL on the artwork host allowlist is ever published to
	// Discord; the field is carried here so the daemon can use it without a
	// second IPC request.
	AlbumArtURL string `json:"album_art_url"`
	// StreamTitle is the live metadata a stream reports, such as the current
	// song on a radio station. It changes without a track change, so it is part
	// of PresenceKey rather than of the identity fields.
	StreamTitle string `json:"stream_title"`
	// Live says the track has no boundary, so a progress bar cannot describe it.
	// Older plugins omit both fields.
	Live     bool  `json:"live"`
	Year     int   `json:"year"`
	Duration int64 `json:"duration"`
	Position int64 `json:"position"`
	Stream   bool  `json:"stream"`
	// PluginVersion is the release that published this snapshot. It is reporting
	// metadata for mismatched-pairing detection, not part of the track, so it is
	// absent from PresenceKey and TrackKey. Older plugins omit it.
	PluginVersion string `json:"plugin_version"`
	ObservedAt    int64  `json:"-"`
	StartedAt     int64  `json:"-"`
}

// Validate rejects malformed or unreasonably large plugin payloads.
//
// The bounded text fields are listed once and held to both of their rules by
// two passes over that one list, so a field cannot be added to one rule and
// left out of the other. The passes run the length rule before the NUL rule,
// which keeps the error for a payload that breaks both the message it has
// always been.
//
// Status is not in the list. The allowlist above admits three literals, so a
// status that was oversized or carried a NUL has already been refused by the
// time either pass runs, and a row for it would pin nothing.
func (s State) Validate() error {
	if s.Status != "playing" && s.Status != "paused" && s.Status != "stopped" {
		return errors.New("playback snapshot contains an invalid status")
	}
	text := []struct {
		value string
		limit int
	}{
		{s.Title, 4096},
		{s.Artist, 4096},
		{s.Album, 4096},
		{s.Path, 16384},
		{s.AlbumArtURL, 8192},
		{s.StreamTitle, 4096},
		{s.PluginVersion, 32},
	}
	for _, field := range text {
		if len(field.value) > field.limit {
			return errors.New("playback snapshot contains oversized fields")
		}
	}
	for _, field := range text {
		if strings.ContainsRune(field.value, 0) {
			return errors.New("playback snapshot contains invalid text")
		}
	}
	if s.Duration < 0 || s.Duration > maxPlaybackSeconds || s.Position < 0 || s.Position > maxPlaybackSeconds || s.Year < 0 || s.Year > 9999 {
		return errors.New("playback snapshot contains invalid numeric fields")
	}
	return nil
}

// IsPlaying reports whether the snapshot should currently be visible. A live
// stream with no title of its own is still playing when it carries a stream
// title; clearing it would make the card vanish whenever the station sent
// metadata and the track did not.
func (s State) IsPlaying() bool {
	if s.Status != "playing" {
		return false
	}
	if strings.TrimSpace(s.Title) != "" {
		return true
	}
	return s.Stream && strings.TrimSpace(s.StreamTitle) != ""
}

// TrackKey identifies the source track without exposing its path to Discord.
func (s State) TrackKey() string {
	return strings.Join([]string{s.Path, s.Title, s.Artist, s.Album, strconv.FormatInt(s.Duration, 10)}, "\x00")
}

// ArtworkKey identifies the track together with the cover the plugin supplied.
// The URL is deliberately absent from TrackKey: Cliamp can fill some covers on
// demand, after the track already started, and a late cover must re-run the
// artwork lookup without re-anchoring the progress timeline the way a track
// change does.
func (s State) ArtworkKey() string {
	return s.TrackKey() + "\x00" + s.AlbumArtURL
}

// PresenceKey contains only values that affect the Discord activity. PluginVersion
// is deliberately excluded: a plugin upgrade changes no rendered field, so
// including it would force a needless activity update on every upgrade.
func (s State) PresenceKey() string {
	if !s.IsPlaying() {
		return "clear"
	}
	return strings.Join([]string{
		s.Status, s.Title, s.Artist, s.Album, s.StreamTitle,
		strconv.FormatInt(s.Duration, 10), strconv.FormatInt(s.StartedAt, 10),
		strconv.FormatBool(s.Stream), strconv.FormatBool(s.Live),
	}, "\x00")
}
