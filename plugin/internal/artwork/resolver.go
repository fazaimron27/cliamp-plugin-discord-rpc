package artwork

// This file composes the sources a track's artwork can come from. The merge is
// per field rather than per source, and that is the whole reason the type
// exists: the image is taken from the first source that has one, while the
// track and artist pages come from the first catalog that has them. A source
// that returned early with its own TrackInfo would silently drop the fields it
// did not supply, which costs Spotify, Mixcloud and the podcast providers their
// exact links the moment they gain an image.
//
// The merge itself lives in Lookup: Resolve drives the same state machine to
// completion, so blocking and incremental callers cannot drift apart.

import (
	"context"
	"errors"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/provider"
)

// Request identifies the track whose artwork is wanted. It carries the path
// because provider-specific and catalog sources are keyed on it, and the names
// because Last.fm can only be asked by name.
type Request struct {
	Path   string
	Artist string
	Title  string
	// AlbumArtURL is the cover the player carried with the track, when it had
	// one. An empty value leaves that source with nothing to contribute.
	AlbumArtURL string
	// Target, when non-nil, is an already resolved reading of Path. The engine
	// supplies it so starting a lookup does not validate the same state twice.
	// A nil value makes the resolver resolve Path itself.
	Target *provider.Target
	// Covered reports that the card already has a provider track page and a
	// usable image. A true value publishes the known image without asking the
	// general catalogs or provider-specific artwork sources, whose track pages
	// are shadowed by the provider page and whose images are outranked. The
	// resolver still checks that it has an image before it trusts the flag.
	Covered bool
	// SkipCatalog stops the lookup after the free derived step. It is for a
	// live stream with no song metadata, where the station name is not a track
	// title and catalog searches cannot return anything meaningful.
	SkipCatalog bool
}

// Resolver merges the artwork sources for one track: the image from the first
// of the derived thumbnail, the cover carried in the request, the declared
// provider-specific sources, Last.fm and MusicBrainz that has one, and the
// pages from the first of Last.fm, MusicBrainz and the provider that has them.
//
// The general sources keep their own shapes rather than sharing an interface,
// because they are different things and the shapes are what say so. The
// thumbnail is a parse of the path: free, errorless, and known before any
// request is made. The carried cover arrives in the request and still needs the
// host allowlist. Last.fm yields the pages and an image. MusicBrainz yields the
// pages and, through Cover Art Archive, an album-level image. Provider-specific
// sources enter through the generic ProviderSource contract and are supplied by
// the composition root; this core never names a provider.
type Resolver struct {
	// Derived overrides the path-derived thumbnail source. A nil value uses the
	// thumbnail from provider.Resolve, which is what an engine wants; a
	// function returning false lets a test model a path with no free image.
	Derived func(string) (string, bool)
	// LastFM supplies the track and artist pages, and an image when its key has
	// Pro. It is optional; a nil value or an empty key is a keyless install.
	LastFM *LastFM
	// ProviderSources are provider-specific network artwork sources, keyed on
	// a validated provider target. Their placement decides where each runs in
	// the ladder. A nil list contributes nothing.
	ProviderSources []ProviderSource
	// MusicBrainz is the residue catalog and cover source. It is consulted when
	// a page is still missing, when a provider page has no provider artist link
	// to show for a nonblank artist, or when no earlier source supplied an
	// image. Its cover is album-level, which is why it comes last.
	MusicBrainz *MusicBrainz
}

// Resolve merges the sources for one track, reporting the merged answer through
// report as it becomes known rather than only once it is complete.
//
// report is called once, and twice when the playback path answers: the derived
// thumbnail is reported before any request is made, and reported again when the
// catalogs answer. That first report is the whole reason the seam exists. The
// thumbnail is a parse of the path and costs nothing, while the paths that
// supply one are exactly the paths whose card renders the provider link in
// place of the catalog pages, so waiting would hold a free answer behind
// requests whose responses that card does not use.
//
// Every call carries a complete merged answer rather than one source's own
// contribution, so the per-field precedence above holds for each of them and no
// report can shadow a field an earlier source supplied.
//
// Errors are reported alongside the merged answer rather than instead of it,
// because the two are about different things: a catalog failure costs the links
// or the image, not both, and what was resolved is still worth publishing. A
// failure from any source is joined into the one error the report carries, so
// none is silently swallowed. The caller latches and reports it.
//
// Resolve is the blocking driver over Lookup: it performs no request of its own
// and waits out MusicBrainz pacing on the context. The caller still receives
// the same staged reports as the incremental engine.
func (r Resolver) Resolve(ctx context.Context, request Request, report func(TrackInfo, error)) {
	lookup, result := r.Begin(request)
	for {
		if result.Report {
			report(result.Info, result.Err)
		}
		if result.Done {
			return
		}
		if result.Wait > 0 {
			if err := waitFor(ctx, result.Wait); err != nil {
				lookup.failures = append(lookup.failures, err)
				report(lookup.info, errors.Join(lookup.failures...))
				return
			}
		}
		result = lookup.step(ctx)
	}
}

// derived reports the thumbnail the playback path identifies, if any.
func (r Resolver) derived(path string, target provider.Target) (string, bool) {
	if r.Derived != nil {
		return r.Derived(path)
	}
	return target.Thumbnail, target.HasThumbnail
}

// waitFor waits delay or until ctx is done, whichever comes first.
func waitFor(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
