package artwork

// This file composes the sources a track's artwork can come from. The merge is
// per field rather than per source, and that is the whole reason the type
// exists: the image is taken from the first source that has one, while the
// track and artist pages come from the first catalog that has them. A source
// that returned early with its own TrackInfo would silently drop the fields it
// did not supply, which costs Spotify, Mixcloud and the podcast providers their
// exact links the moment they gain an image.
//
// The sources are ordered by what they cost and by what they are for. The path
// supplies a thumbnail for free. The player supplies the exact cover from the
// snapshot, and only a snapshot without one costs a state.get round trip.
// Last.fm supplies pages, and an image when its key has Pro. SoundCloud supplies
// the track's own cover for a SoundCloud page, once the player has not.
// MusicBrainz and Cover Art Archive are the residue, consulted only for a track
// no provider page covers and an image no cheaper source supplied.

import (
	"context"
	"errors"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/tracklink"
)

// Request identifies the track whose artwork is wanted. It carries the path
// because two of the sources key on it, and the names because Last.fm can only
// be asked by name.
type Request struct {
	Path   string
	Artist string
	Title  string
	// AlbumArtURL is the cover the plugin published with the track, when it
	// carried one. An empty value asks the player over state.get instead.
	AlbumArtURL string
	// Covered reports that the card already has every field Last.fm could
	// supply: a provider track page, a provider artist link, and an image. A
	// true value publishes the known image without asking Last.fm, whose pages
	// are shadowed by the provider links and whose image is outranked. The
	// resolver still checks that it has an image before it trusts the flag.
	Covered bool
}

// Resolver merges the artwork sources for one track: the image from the first
// of Derived, Player, SoundCloud, LastFM and MusicBrainz that has one, and the
// pages from the first of LastFM and MusicBrainz that has them.
//
// The sources keep their own shapes rather than sharing an interface, because
// they are different things and the shapes are what say so. Derived is a parse
// of the path: free, errorless, and known before any request is made. Player is
// a round trip that yields an image and nothing else. LastFM yields the pages
// and an image. MusicBrainz yields the pages and, through Cover Art Archive, an
// album-level image. One type over all four would have to carry whether it is
// free, which fields it may answer, and where it sits in each of two orders —
// and the call order and the precedence order differ, so it would describe the
// exceptions rather than remove them.
type Resolver struct {
	// Derived is the path-derived source, a pure function of the playback path
	// with no I/O. It is consulted before the player, whose answer costs a round
	// trip; Last.fm is still asked first, because a configured key owns the
	// pages. A nil value contributes nothing, which is what an unconfigured
	// daemon wants.
	Derived func(string) (string, bool)
	// Player is the artwork the player reports for the track itself: the cover
	// the plugin published with the snapshot, or the player's own answer over
	// state.get when the snapshot had none. Only the second costs a round trip,
	// so Derived still short-circuits it. A nil value contributes nothing.
	Player *Player
	// LastFM supplies the track and artist pages, and an image when its key has
	// Pro. It is optional; a nil value or an empty key is a keyless install.
	LastFM *LastFM
	// SoundCloud supplies the track's own cover, read from the page's public
	// oEmbed document, when the path is a SoundCloud track. Its cover outranks
	// Last.fm's catalog image and MusicBrainz's album cover because it is the
	// track's own art, and it is consulted after the player because a snapshot
	// cover costs no request. A nil value contributes nothing.
	SoundCloud *SoundCloud
	// MusicBrainz is the residue catalog and cover source. It is consulted only
	// when the path identified no provider page and Last.fm did not supply the
	// pages, or when no earlier source supplied an image. Its cover is
	// album-level, which is why it comes last.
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
// Last.fm is asked first because a configured key is the user's choice and its
// pages are exact. MusicBrainz is the keyless residue: its pages are searched
// when the path identified no provider page, the player supplied no publishable
// image, and a page is still missing; its cover is checked when no earlier
// source supplied an image. Its pages never displace a provider link, and its
// Cover Art Archive image is album-level, so it comes last. A track MusicBrainz
// does not recognize simply keeps the fields it already had.
//
// A provider track with no image is the one case where the two halves differ:
// the pages are already the provider's, but the card still has no picture, so
// the cover half runs and the page half is ignored. That is the residue this
// lookup exists for, not a request made for a card that was already complete.
// SoundCloud is the provider whose own document can fill that image. Its cover
// outranks both catalogs because it is the track's own art, so it is used
// whatever Last.fm answered, and MusicBrainz is not asked once it resolves.
// That is what keeps a SoundCloud card independent of MusicBrainz being
// reachable.
//
// The player stays behind Last.fm because it is consulted for every path and a
// socket nobody is listening on costs its timeout; moving it first would charge
// that timeout to every track to save a round trip on the ones that get an
// image. A snapshot that already carries the cover pays nothing either way.
// SoundCloud stays behind the player because it costs a request, and only a
// SoundCloud path can answer, so a card that already has a snapshot cover is
// not asked about.
//
// Errors are reported alongside the merged answer rather than instead of it,
// because the two are about different things: a catalog failure costs the links
// or the image, not both, and what was resolved is still worth publishing. A
// failure from either catalog is joined into the one error the report carries,
// so neither is silently swallowed. The caller latches and reports it.
//
// A request marked Covered skips every catalog. The card already has the
// provider's track and artist links and an image, so the catalogs could change
// nothing it renders; asking anyway costs a Pro-gated request or a rate-limited
// search whose answer is discarded. The image comes from the derived source
// when the path has one, otherwise from the snapshot cover, and a Covered
// request whose image turns out to be unusable falls through to the normal
// merge rather than publishing nothing.
func (r Resolver) Resolve(ctx context.Context, request Request, report func(TrackInfo, error)) {
	image, hasImage := r.derived(request.Path)

	if request.Covered {
		if !hasImage {
			image = artworkURL(request.AlbumArtURL)
		}
		if image != "" {
			report(TrackInfo{Image: image}, nil)
			return
		}
	}

	if hasImage {
		report(TrackInfo{Image: image}, nil)
	}

	_, hasProviderPage := tracklink.Find(request.Path)
	var failures []error
	info := TrackInfo{Image: image}

	if r.LastFM.Enabled() {
		lastfm, err := r.LastFM.Resolve(ctx, request.Artist, request.Title)
		if err != nil {
			failures = append(failures, err)
		}
		info.TrackURL, info.ArtistURL, info.Source = lastfm.TrackURL, lastfm.ArtistURL, lastfm.Source
		if info.Image == "" {
			info.Image = lastfm.Image
		}
	}

	playerImage := ""
	if !hasImage {
		playerImage = r.playerImage(ctx, request)
		if playerImage != "" {
			info.Image = playerImage
		}
	}

	if !hasImage && playerImage == "" && r.SoundCloud != nil {
		cover, err := r.SoundCloud.Artwork(ctx, request.Path)
		if err != nil {
			failures = append(failures, err)
		} else if cover != "" {
			info.Image = cover
		}
	}

	needPages := !hasProviderPage && playerImage == "" &&
		(info.TrackURL == "" || info.ArtistURL == "")
	needCover := info.Image == ""
	if r.MusicBrainz != nil && (needPages || needCover) {
		match, err := r.MusicBrainz.Search(ctx, request.Artist, request.Title)
		if err != nil {
			failures = append(failures, err)
		}
		if !hasProviderPage {
			if info.TrackURL == "" && match.TrackURL != "" {
				info.TrackURL = match.TrackURL
				info.Source = SourceMusicBrainz
			}
			if info.ArtistURL == "" {
				info.ArtistURL = match.ArtistURL
			}
		}
		if info.Image == "" && match.ReleaseGroup != "" {
			cover, err := r.MusicBrainz.Cover(ctx, match.ReleaseGroup)
			if err != nil {
				failures = append(failures, err)
			}
			info.Image = cover
		}
	}

	report(info, errors.Join(failures...))
}

// derived reports the thumbnail the playback path identifies, if any.
func (r Resolver) derived(path string) (string, bool) {
	if r.Derived == nil {
		return "", false
	}
	return r.Derived(path)
}

// playerImage asks the player for its own artwork, treating a failure as
// absence. A build that predates state.get, a socket nobody is listening on and
// a refused URL are all the same state of knowledge — the player supplied
// nothing usable — and none of them is worth a log line on every track change,
// which is what a pre-v2.0.0 build would produce.
func (r Resolver) playerImage(ctx context.Context, request Request) string {
	if r.Player == nil {
		return ""
	}
	return r.Player.Resolve(ctx, request).Image
}
