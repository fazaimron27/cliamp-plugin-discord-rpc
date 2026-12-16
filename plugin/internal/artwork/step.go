package artwork

// This file holds the incremental form of the artwork merge. A Wasm guest has
// one serialized callback budget, so it cannot run Resolve's blocking sequence
// of requests inside one call. Begin performs the free derived step, and each
// Step performs at most one provider request before returning; the caller
// schedules the next Step and a pacing wait on its own timer.

import (
	"context"
	"errors"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/tracklink"
)

// StepResult is one increment of a lookup. Report carries the merged answer
// when it becomes known; Done closes the lookup; Wait asks the caller to wait
// before calling Step again without making a request.
type StepResult struct {
	Report bool
	Info   TrackInfo
	Err    error
	Done   bool
	Wait   time.Duration
}

// Lookup is the incremental merge of the artwork sources for one request.
type Lookup struct {
	resolver Resolver
	request  Request
	stage    int

	info            TrackInfo
	hasImage        bool
	hasProviderPage bool
	playerImage     string
	match           Match
	failures        []error
}

const (
	stageLastFM = iota
	stagePlayer
	stageSoundCloud
	stageMusicBrainzSearch
	stageMusicBrainzCover
	stageDone
)

// Begin starts a lookup and performs the one source that needs no request.
// A derived image is reported at once, matching the daemon's staged resolver.
func (r Resolver) Begin(request Request) (*Lookup, StepResult) {
	lookup := &Lookup{resolver: r, request: request}
	image, hasImage := r.derived(request.Path)

	if request.Covered {
		if !hasImage {
			image = artworkURL(request.AlbumArtURL)
		}
		if image != "" {
			lookup.info.Image = image
			lookup.stage = stageDone
			return lookup, StepResult{Report: true, Info: lookup.info, Done: true}
		}
	}

	lookup.hasImage = hasImage
	if hasImage {
		lookup.info.Image = image
	}
	_, lookup.hasProviderPage = tracklink.Find(request.Path)
	if hasImage {
		return lookup, StepResult{Report: true, Info: lookup.info}
	}
	return lookup, StepResult{}
}

// Step advances the lookup to its next network-capable source and returns.
// One call makes at most one HTTP request and never sleeps.
func (l *Lookup) Step() StepResult {
	ctx := context.Background()
	for {
		switch l.stage {
		case stageLastFM:
			l.stage = stagePlayer
			if l.resolver.LastFM == nil || !l.resolver.LastFM.Enabled() {
				continue
			}
			lastFM, err := l.resolver.LastFM.Resolve(ctx, l.request.Artist, l.request.Title)
			if err != nil {
				l.failures = append(l.failures, err)
			}
			l.info.TrackURL, l.info.ArtistURL, l.info.Source = lastFM.TrackURL, lastFM.ArtistURL, lastFM.Source
			if l.info.Image == "" {
				l.info.Image = lastFM.Image
			}
			return StepResult{}

		case stagePlayer:
			l.stage = stageSoundCloud
			if l.hasImage {
				continue
			}
			l.playerImage = l.resolver.playerImage(ctx, l.request)
			if l.playerImage != "" {
				l.info.Image = l.playerImage
			}
			continue

		case stageSoundCloud:
			l.stage = stageMusicBrainzSearch
			if l.hasImage || l.playerImage != "" || l.resolver.SoundCloud == nil {
				continue
			}
			cover, err := l.resolver.SoundCloud.Artwork(ctx, l.request.Path)
			if err != nil {
				l.failures = append(l.failures, err)
			} else if cover != "" {
				l.info.Image = cover
			}
			return StepResult{}

		case stageMusicBrainzSearch:
			if !l.needPages() && l.info.Image != "" {
				l.stage = stageDone
				continue
			}
			if l.resolver.MusicBrainz == nil {
				l.stage = stageMusicBrainzCover
				continue
			}
			if wait := l.resolver.MusicBrainz.PaceWait(); wait > 0 {
				return StepResult{Wait: wait}
			}
			match, err := l.resolver.MusicBrainz.Search(ctx, l.request.Artist, l.request.Title)
			if err != nil {
				l.failures = append(l.failures, err)
			}
			l.match = match
			if !l.hasProviderPage {
				if l.info.TrackURL == "" && match.TrackURL != "" {
					l.info.TrackURL = match.TrackURL
					l.info.Source = SourceMusicBrainz
				}
				if l.info.ArtistURL == "" {
					l.info.ArtistURL = match.ArtistURL
				}
			}
			l.stage = stageMusicBrainzCover
			return StepResult{}

		case stageMusicBrainzCover:
			if l.info.Image != "" || l.match.ReleaseGroup == "" || l.resolver.MusicBrainz == nil {
				l.stage = stageDone
				continue
			}
			if wait := l.resolver.MusicBrainz.PaceWait(); wait > 0 {
				return StepResult{Wait: wait}
			}
			l.stage = stageDone
			cover, err := l.resolver.MusicBrainz.Cover(ctx, l.match.ReleaseGroup)
			if err != nil {
				l.failures = append(l.failures, err)
			} else {
				l.info.Image = cover
			}
			continue

		default:
			return StepResult{Report: true, Info: l.info, Err: errors.Join(l.failures...), Done: true}
		}
	}
}

// needPages applies the daemon resolver's page rule to the incrementally known
// fields.
func (l *Lookup) needPages() bool {
	return !l.hasProviderPage && l.playerImage == "" &&
		(l.info.TrackURL == "" || l.info.ArtistURL == "")
}
