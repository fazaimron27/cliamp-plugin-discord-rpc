// Package playback validates playback state built by the Cliamp plugin.
package playback

// This file holds the playback state contract the plugin builds and the engine
// drives. Validate rejects payloads outside its bounds, and IsPlaying, TrackKey,
// and PresenceKey derive the values the engine asks a state for.

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

const maxPlaybackSeconds = int64(365 * 24 * time.Hour / time.Second)

// State is the playback snapshot built from one Cliamp event.
type State struct {
	Status string `json:"status"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Album  string `json:"album"`
	Path   string `json:"path"`
	// AlbumArtURL is the cover Cliamp reported for the track. It is optional:
	// a track with no cover leaves it empty. Only an HTTPS URL on the artwork
	// host allowlist is ever published to Discord; the field is carried here so
	// the engine can use it without another host request.
	AlbumArtURL string `json:"album_art_url"`
	// StreamTitle is the live metadata a stream reports, such as the current
	// song on a radio station. It changes without a track change, so it is part
	// of PresenceKey rather than of the identity fields.
	StreamTitle string `json:"stream_title"`
	// Live says the track has no boundary, so a progress bar cannot describe it.
	Live     bool  `json:"live"`
	Year     int   `json:"year"`
	Duration int64 `json:"duration"`
	Position int64 `json:"position"`
	Stream   bool  `json:"stream"`
	// PluginVersion is the plugin release that built this state. It is reporting
	// metadata, not part of the track, so it is absent from PresenceKey and
	// TrackKey.
	PluginVersion string `json:"plugin_version"`
	// ObservedAt is the host Unix time at which the engine accepted the state.
	ObservedAt int64 `json:"-"`
	// StartedAt is the derived Unix start of the progress timeline.
	StartedAt int64 `json:"-"`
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

// IsPlaying reports whether the state should currently be visible. A live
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

// TrackName renders the track as the announcement and diagnostics screen name
// it. Either half can be absent, so a separator is only added when both are
// there. The album follows in parentheses and only when there is a name to
// attach it to; it is last so a narrow status line drops it before the title.
func (s State) TrackName() string {
	name := ""
	switch {
	case s.Artist != "" && s.Title != "":
		name = s.Artist + " - " + s.Title
	case s.Artist != "":
		name = s.Artist
	default:
		name = s.Title
	}
	if name != "" && s.Album != "" {
		name += " (" + s.Album + ")"
	}
	return name
}
