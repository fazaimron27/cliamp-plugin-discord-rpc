package artwork

// This file holds the artwork merge and its incremental driver. A Wasm guest
// has one serialized callback budget, so it cannot run Resolve's blocking
// sequence of requests inside one call. Begin performs the free derived step,
// and each Step performs at most one provider request before returning; the
// caller schedules the next Step and a pacing wait on its own timer.
//
// The merge is per field rather than per source: the image comes from the
// first of the derived thumbnail, the carried cover, a provider-specific
// source, Last.fm and MusicBrainz that has one. Catalog pages come from the
// first of Last.fm and MusicBrainz that has them, while a provider track page
// always outranks a catalog track page. A provider artist search outranks a
// catalog artist page, but MusicBrainz may still fill the exact artist page
// when the provider has no artist search for a nonblank artist. Provider
// sources enter through the generic ProviderSource contract, so no provider
// name appears in this core. The blocking Resolve drives this same state
// machine, so both callers share one merge and one set of cost rules.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/provider"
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
	target   provider.Target

	providerTrack []ProviderSource
	providerIndex int

	info              TrackInfo
	hasDerived        bool
	hasProviderPage   bool
	hasProviderArtist bool
	hasProviderImage  bool
	playerImage       string
	match             Match
	failures          []error
}

const (
	stageLastFM = iota
	stagePlayer
	stageProviderTrack
	stageMusicBrainzSearch
	stageMusicBrainzCover
	stageDone
)

// Begin starts a lookup and performs the one source that needs no request.
// A derived image is reported at once, matching the staged Resolve path. A
// Covered request whose image is present finishes here with no network step;
// one whose image is unusable falls through to the normal merge.
func (r Resolver) Begin(request Request) (*Lookup, StepResult) {
	lookup := &Lookup{resolver: r, request: request}
	if request.Target != nil {
		lookup.target = *request.Target
	} else {
		lookup.target = provider.Resolve(request.Path)
	}
	image, hasDerived := r.derived(request.Path, lookup.target)

	if request.Covered {
		if !hasDerived {
			image = artworkURL(request.AlbumArtURL)
		}
		if image != "" {
			lookup.info.Image = image
			lookup.stage = stageDone
			return lookup, StepResult{Report: true, Info: lookup.info, Done: true}
		}
	}

	lookup.hasDerived = hasDerived
	if hasDerived {
		lookup.info.Image = image
	}
	if request.SkipCatalog {
		lookup.stage = stageDone
		return lookup, StepResult{Report: true, Info: lookup.info, Done: true}
	}
	lookup.hasProviderPage = lookup.target.HasLink
	if lookup.hasProviderPage {
		_, lookup.hasProviderArtist = lookup.target.Link.ArtistSearch(request.Artist)
	}
	for _, source := range r.ProviderSources {
		if source != nil && source.Placement() == PlacementTrackArtwork {
			lookup.providerTrack = append(lookup.providerTrack, source)
		}
	}
	if hasDerived {
		return lookup, StepResult{Report: true, Info: lookup.info}
	}
	return lookup, StepResult{}
}

// Step advances the lookup to its next network-capable source and returns.
// One call makes at most one HTTP request and never sleeps.
func (l *Lookup) Step() StepResult {
	return l.step(context.Background())
}

// step is the context-aware form Step and Resolve share, so a blocking caller
// cancels in-flight requests while the guest keeps the background context.
func (l *Lookup) step(ctx context.Context) StepResult {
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
			l.info.TrackURL, l.info.ArtistURL = lastFM.TrackURL, lastFM.ArtistURL
			if l.info.Image == "" {
				l.info.Image = lastFM.Image
			}
			return StepResult{}

		case stagePlayer:
			l.stage = stageProviderTrack
			if l.hasDerived {
				continue
			}
			l.playerImage = artworkURL(l.request.AlbumArtURL)
			if l.playerImage != "" {
				l.info.Image = l.playerImage
			}
			continue

		case stageProviderTrack:
			if l.hasDerived || l.playerImage != "" || l.hasProviderImage {
				l.stage = stageMusicBrainzSearch
				continue
			}
			if l.providerIndex >= len(l.providerTrack) {
				l.stage = stageMusicBrainzSearch
				continue
			}
			source := l.providerTrack[l.providerIndex]
			if !source.Handles(l.target) {
				l.providerIndex++
				continue
			}
			if paced, ok := source.(pacedProviderSource); ok {
				if wait := paced.PaceWait(); wait > 0 {
					return StepResult{Wait: wait}
				}
			}
			l.providerIndex++
			result, err := source.Resolve(ctx, l.request, l.target)
			if err != nil {
				l.failures = append(l.failures, err)
			}
			image := artworkURL(result.Image)
			if image != "" {
				l.info.Image = image
				l.hasProviderImage = true
			}
			return StepResult{}

		case stageMusicBrainzSearch:
			if !l.needPages() && l.info.Image != "" {
				l.stage = stageDone
				continue
			}
			if l.resolver.MusicBrainz == nil {
				l.stage = stageDone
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
			l.applyMatch(match)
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

// needPages applies the merge's page rule to the incrementally known fields.
// Without a provider page it keeps the existing residue rule, including the
// player-image short circuit. With a provider page the provider track page
// already wins, so the only missing page worth searching for is an exact
// artist page for a route-less provider when the artist is nonblank.
func (l *Lookup) needPages() bool {
	if l.hasProviderPage {
		return !l.hasProviderArtist && strings.TrimSpace(l.request.Artist) != "" &&
			l.info.ArtistURL == ""
	}
	return l.playerImage == "" && (l.info.TrackURL == "" || l.info.ArtistURL == "")
}

// applyMatch merges a MusicBrainz answer without displacing a provider track
// page or a provider artist search. When the provider page has no artist search
// route, an exact artist page still fills an empty artist link. An empty field
// in match changes nothing.
func (l *Lookup) applyMatch(match Match) {
	if l.hasProviderPage {
		if !l.hasProviderArtist && l.info.ArtistURL == "" {
			l.info.ArtistURL = match.ArtistURL
		}
		return
	}
	if l.info.TrackURL == "" {
		l.info.TrackURL = match.TrackURL
	}
	if l.info.ArtistURL == "" {
		l.info.ArtistURL = match.ArtistURL
	}
}
