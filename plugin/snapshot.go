// Command discord-rpc publishes Cliamp playback snapshots for cliamp-rpcd.
package main

// This file builds the wire snapshot and its fallback rules without host
// calls, so a native test can hold the payload to the daemon's contract.

import (
	"math"
	"strings"
)

// pluginVersion is the release this plugin reports to cliamp-rpcd. It must
// match the version in plugin.json and the daemon's release line.
const pluginVersion = "1.18.0"

// defaultTransport is the transport the daemon also assumes when config.toml
// names none. The WebAssembly plugin only implements it.
const defaultTransport = "ipc"

// snapshot is the complete playback document the daemon accepts. Every field
// is always present, because an event carries only what changed and the daemon
// reads each snapshot on its own.
type snapshot struct {
	Status        string `json:"status"`
	Title         string `json:"title"`
	Artist        string `json:"artist"`
	Album         string `json:"album"`
	Path          string `json:"path"`
	AlbumArtURL   string `json:"album_art_url"`
	StreamTitle   string `json:"stream_title"`
	Live          bool   `json:"live"`
	Year          int    `json:"year"`
	Duration      int64  `json:"duration"`
	Position      int64  `json:"position"`
	Stream        bool   `json:"stream"`
	PluginVersion string `json:"plugin_version"`
}

// playbackEvent is the part of an event this plugin reads. Pointers separate a
// field the event carried from one it left out, which is what decides whether
// the player or the event is the source of that field.
type playbackEvent struct {
	Status      *string  `json:"status"`
	Title       *string  `json:"title"`
	Artist      *string  `json:"artist"`
	Album       *string  `json:"album"`
	Path        *string  `json:"path"`
	AlbumArtURL *string  `json:"album_art_url"`
	StreamTitle *string  `json:"stream_title"`
	Live        *bool    `json:"live"`
	Year        *float64 `json:"year"`
	Duration    *float64 `json:"duration"`
	Position    *float64 `json:"position"`
	Stream      *bool    `json:"stream"`
}

// playerState is the subset of the player.get answer this plugin needs. The
// stream title is the live ICY text, which playback.state also carries on a
// stream but track.change does not.
type playerState struct {
	Status      string  `json:"status"`
	Duration    float64 `json:"duration"`
	Position    float64 `json:"position"`
	StreamTitle string  `json:"stream_title"`
}

// trackState is the subset of the track.get answer this plugin needs. Live says
// the track has no boundary, so a progress bar would be a lie; only track.get
// reports it, because it depends on the engine.
type trackState struct {
	Title       string  `json:"title"`
	Artist      string  `json:"artist"`
	Album       string  `json:"album"`
	Path        string  `json:"path"`
	AlbumArtURL string  `json:"album_art_url"`
	Live        bool    `json:"live"`
	Year        float64 `json:"year"`
	Stream      bool    `json:"stream"`
}

// fallbackSource reads the live player and track when an event omits a field.
type fallbackSource interface {
	Player() (playerState, error)
	Track() (trackState, error)
}

// buildSnapshot assembles the document for one event. It reports false when
// there is no usable status, which is how the plugin withholds a snapshot
// rather than publish one the daemon would reject and retain in place of the
// last good one.
func buildSnapshot(event playbackEvent, forcedStatus string, source fallbackSource) (snapshot, bool, error) {
	status, haveStatus := forcedStatus, forcedStatus != ""
	if !haveStatus && event.Status != nil {
		status, haveStatus = *event.Status, true
	}
	if !haveStatus {
		player, err := source.Player()
		if err != nil {
			return snapshot{}, false, err
		}
		status = player.Status
	}
	if status == "" {
		return snapshot{}, false, nil
	}

	title, err := pick(event.Title, func() (string, error) {
		track, err := source.Track()
		return track.Title, err
	})
	if err != nil {
		return snapshot{}, false, err
	}
	artist, err := pick(event.Artist, func() (string, error) {
		track, err := source.Track()
		return track.Artist, err
	})
	if err != nil {
		return snapshot{}, false, err
	}
	album, err := pick(event.Album, func() (string, error) {
		track, err := source.Track()
		return track.Album, err
	})
	if err != nil {
		return snapshot{}, false, err
	}
	path, err := pick(event.Path, func() (string, error) {
		track, err := source.Track()
		return track.Path, err
	})
	if err != nil {
		return snapshot{}, false, err
	}
	albumArt, err := pick(event.AlbumArtURL, func() (string, error) {
		track, err := source.Track()
		return track.AlbumArtURL, err
	})
	if err != nil {
		return snapshot{}, false, err
	}
	streamTitle, err := pick(event.StreamTitle, func() (string, error) {
		player, err := source.Player()
		return player.StreamTitle, err
	})
	if err != nil {
		return snapshot{}, false, err
	}
	live, err := pick(event.Live, func() (bool, error) {
		track, err := source.Track()
		return track.Live, err
	})
	if err != nil {
		return snapshot{}, false, err
	}
	stream, err := pick(event.Stream, func() (bool, error) {
		track, err := source.Track()
		return track.Stream, err
	})
	if err != nil {
		return snapshot{}, false, err
	}
	year, err := pick(event.Year, func() (float64, error) {
		track, err := source.Track()
		return track.Year, err
	})
	if err != nil {
		return snapshot{}, false, err
	}
	duration, err := pick(event.Duration, func() (float64, error) {
		player, err := source.Player()
		return player.Duration, err
	})
	if err != nil {
		return snapshot{}, false, err
	}
	position, err := pick(event.Position, func() (float64, error) {
		player, err := source.Player()
		return player.Position, err
	})
	if err != nil {
		return snapshot{}, false, err
	}

	return snapshot{
		Status:        status,
		Title:         title,
		Artist:        artist,
		Album:         album,
		Path:          path,
		AlbumArtURL:   publishableAlbumArt(albumArt),
		StreamTitle:   streamTitle,
		Live:          live,
		Year:          int(wholeSeconds(year)),
		Duration:      wholeSeconds(duration),
		Position:      wholeSeconds(position),
		Stream:        stream,
		PluginVersion: pluginVersion,
	}, true, nil
}

// maxAlbumArtURL bounds the cover URL the snapshot carries. Cliamp reports art
// it holds as a file: URL for a local tag and, for some providers, as a data:
// URL holding the image itself. A data: URL would copy the image into every
// snapshot — playback.state fires once a second — and can exceed the host's
// publish limit, so it is left empty and the daemon asks the player instead. A
// file: URL is short and safe to forward, and the daemon refuses it (Discord
// cannot fetch it) without that round trip.
const maxAlbumArtURL = 8192

// publishableAlbumArt returns the cover URL worth putting on the wire.
func publishableAlbumArt(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxAlbumArtURL || strings.HasPrefix(strings.ToLower(raw), "data:") {
		return ""
	}
	return raw
}

// pick returns the event's value when it carried one, and the fallback's
// otherwise.
func pick[T any](value *T, fallback func() (T, error)) (T, error) {
	if value != nil {
		return *value, nil
	}
	return fallback()
}

// wholeSeconds truncates a JSON number to whole seconds. A non-finite value
// cannot come from encoding/json, but the host is another producer and a
// snapshot with an unusable number is worse than one that reports zero.
func wholeSeconds(value float64) int64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	const limit = 1 << 62
	if value >= limit {
		return limit
	}
	if value <= -limit {
		return -limit
	}
	return int64(math.Floor(value))
}

// trackName renders the track as the announcement names it. Either half can
// be absent, so a separator is only added when both are there. The album
// follows in parentheses and only when there is a name to attach it to; it is
// last so a narrow status line drops it before the title.
func trackName(snap snapshot) string {
	name := ""
	switch {
	case snap.Artist != "" && snap.Title != "":
		name = snap.Artist + " - " + snap.Title
	case snap.Artist != "":
		name = snap.Artist
	default:
		name = snap.Title
	}
	if name != "" && snap.Album != "" {
		name += " (" + snap.Album + ")"
	}
	return name
}
