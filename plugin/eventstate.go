package main

// This file turns Cliamp playback events and live player and track reads into
// the playback state the engine drives. Every field an event carries wins; a
// field it omits is read from player.get or track.get once per event, so a
// partial track.change still describes the whole card.

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
)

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

// liveSource reads the live player and track when an event omits a field.
type liveSource interface {
	Player() (playerState, error)
	Track() (trackState, error)
}

// buildState assembles the playback state for one event. It reports false
// when there is no usable status, which is how the plugin withholds a state
// rather than handing the engine a trackless clear.
func buildState(event playbackEvent, source liveSource) (playback.State, bool, error) {
	status, haveStatus := "", event.Status != nil
	if haveStatus {
		status = *event.Status
	}
	if !haveStatus {
		player, err := source.Player()
		if err != nil {
			return playback.State{}, false, err
		}
		status = player.Status
	}
	if status == "" {
		return playback.State{}, false, nil
	}

	title, err := pick(event.Title, func() (string, error) {
		track, err := source.Track()
		return track.Title, err
	})
	if err != nil {
		return playback.State{}, false, err
	}
	artist, err := pick(event.Artist, func() (string, error) {
		track, err := source.Track()
		return track.Artist, err
	})
	if err != nil {
		return playback.State{}, false, err
	}
	album, err := pick(event.Album, func() (string, error) {
		track, err := source.Track()
		return track.Album, err
	})
	if err != nil {
		return playback.State{}, false, err
	}
	path, err := pick(event.Path, func() (string, error) {
		track, err := source.Track()
		return track.Path, err
	})
	if err != nil {
		return playback.State{}, false, err
	}
	albumArt, err := pick(event.AlbumArtURL, func() (string, error) {
		track, err := source.Track()
		return track.AlbumArtURL, err
	})
	if err != nil {
		return playback.State{}, false, err
	}
	streamTitle, err := pick(event.StreamTitle, func() (string, error) {
		player, err := source.Player()
		return player.StreamTitle, err
	})
	if err != nil {
		return playback.State{}, false, err
	}
	live, err := pick(event.Live, func() (bool, error) {
		track, err := source.Track()
		return track.Live, err
	})
	if err != nil {
		return playback.State{}, false, err
	}
	stream, err := pick(event.Stream, func() (bool, error) {
		track, err := source.Track()
		return track.Stream, err
	})
	if err != nil {
		return playback.State{}, false, err
	}
	year, err := pick(event.Year, func() (float64, error) {
		track, err := source.Track()
		return track.Year, err
	})
	if err != nil {
		return playback.State{}, false, err
	}
	duration, err := pick(event.Duration, func() (float64, error) {
		player, err := source.Player()
		return player.Duration, err
	})
	if err != nil {
		return playback.State{}, false, err
	}
	position, err := pick(event.Position, func() (float64, error) {
		player, err := source.Player()
		return player.Position, err
	})
	if err != nil {
		return playback.State{}, false, err
	}
	artist, title = streamDisplay(artist, title, streamTitle, stream)

	return playback.State{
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

// stateForEvent reads one event document and fills its omitted fields from
// the live player and track. Errors carry the same wording the log reports.
func stateForEvent(params json.RawMessage, source liveSource) (playback.State, bool, error) {
	event := playbackEvent{}
	if len(params) > 0 && string(params) != "null" {
		if err := json.Unmarshal(params, &event); err != nil {
			return playback.State{}, false, fmt.Errorf("read event: %w", err)
		}
	}
	state, ok, err := buildState(event, source)
	if err != nil {
		return playback.State{}, false, fmt.Errorf("read player state: %w", err)
	}
	return state, ok, nil
}

// streamDisplay mirrors Cliamp's live stream title override so a track.change
// carrying the raw station title and a playback.state carrying Cliamp's split
// display title describe the same track. A stream title in the form
// "Artist - Title" replaces both lines; one without the separator replaces the
// title only; a broken separator with an empty part keeps the track values.
func streamDisplay(artist, title, streamTitle string, stream bool) (string, string) {
	if streamTitle == "" || !stream {
		return artist, title
	}
	if a, t, ok := splitStreamTitle(streamTitle); ok {
		return a, t
	}
	if !strings.Contains(streamTitle, " - ") {
		title = streamTitle
	}
	return artist, title
}

// splitStreamTitle splits an ICY stream title such as "Artist - Title" at the
// first " - ". Both parts must be nonblank for the split to count.
func splitStreamTitle(s string) (artist, title string, ok bool) {
	artist, title, ok = strings.Cut(s, " - ")
	artist, title = strings.TrimSpace(artist), strings.TrimSpace(title)
	if !ok || artist == "" || title == "" {
		return "", "", false
	}
	return artist, title, true
}

// maxAlbumArtURL bounds the cover URL carried in the playback state. Cliamp
// reports art it holds as a file: URL for a local tag and, for some providers,
// as a data: URL holding the image itself. A data: URL would copy the image
// into the state for every playback event and can be very large, so it is left
// empty; the artwork resolver rejects a file: URL anyway because Discord cannot
// fetch it.
const maxAlbumArtURL = 8192

// publishableAlbumArt returns the cover URL worth carrying in playback state.
func publishableAlbumArt(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxAlbumArtURL || strings.HasPrefix(strings.ToLower(raw), "data:") {
		return ""
	}
	return raw
}

// pick returns the event's value when it carried one, and the live source's
// otherwise.
func pick[T any](value *T, live func() (T, error)) (T, error) {
	if value != nil {
		return *value, nil
	}
	return live()
}

// wholeSeconds truncates a JSON number to whole seconds. A non-finite value
// cannot come from encoding/json, but the host is another producer and state
// with an unusable number is worse than one that reports zero.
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
