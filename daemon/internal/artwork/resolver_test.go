package artwork_test

// This file tests the merge that decides which source supplies each field of a
// track's artwork. The rule under test is that the image is the first source
// with one, while the track and artist pages come from the first catalog that
// has them: a source that wins the image must not take the pages with it, and a
// provider page must not be displaced by a catalog's.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/artwork"
	cliampipc "github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/cliamp"
)

// lastFMReturning serves a track.getInfo response carrying the given body, so a
// test can choose which of the three fields Last.fm supplies.
func lastFMReturning(t *testing.T, body string) *artwork.LastFM {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return artwork.NewLastFM("key", artwork.WithEndpoint(server.URL), artwork.WithHTTPClient(server.Client()))
}

// finalAnswer runs a staged resolve to completion and returns the answer it
// finished on, which is what a test asserting the merged result cares about.
// A test that cares about the staging itself collects every report instead.
func finalAnswer(ctx context.Context, resolver artwork.Resolver, request artwork.Request) (artwork.TrackInfo, error) {
	var info artwork.TrackInfo
	var err error
	resolver.Resolve(ctx, request, func(reported artwork.TrackInfo, reportedErr error) {
		info, err = reported, reportedErr
	})
	return info, err
}

// TestResolverAlwaysTakesThePagesFromLastFM pins the merge's whole reason for
// existing. The pages exist in no other source, so they must reach the answer
// whatever supplied the image.
func TestResolverAlwaysTakesThePagesFromLastFM(t *testing.T) {
	resolver := artwork.Resolver{
		LastFM: lastFMReturning(t, `{"track":{"url":"https://www.last.fm/music/A/_/T","artist":{"url":"https://www.last.fm/music/A"}}}`),
	}
	info, err := finalAnswer(context.Background(), resolver, artwork.Request{Path: "spotify:track:abc", Artist: "A", Title: "T"})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if info.TrackURL != "https://www.last.fm/music/A/_/T" {
		t.Errorf("TrackURL = %q; want the Last.fm page", info.TrackURL)
	}
	if info.ArtistURL != "https://www.last.fm/music/A" {
		t.Errorf("ArtistURL = %q; want the Last.fm artist page", info.ArtistURL)
	}
	if info.Source != artwork.SourceLastFM {
		t.Errorf("Source = %q; want %q for the Last.fm page", info.Source, artwork.SourceLastFM)
	}
}

// TestResolverWithoutASourceIsEmpty keeps the seam honest: a resolver with
// nothing behind it answers with nothing rather than failing, which is what a
// daemon running with no API key relies on.
func TestResolverWithoutASourceIsEmpty(t *testing.T) {
	resolver := artwork.Resolver{LastFM: artwork.NewLastFM("")}
	info, err := finalAnswer(context.Background(), resolver, artwork.Request{Path: "/music/song.flac", Artist: "A", Title: "T"})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if info != (artwork.TrackInfo{}) {
		t.Errorf("Resolve() = %+v; want an empty answer", info)
	}
}

// TestResolverPrefersTheDerivedThumbnail covers the derived tier: a video path
// supplies the image, and it outranks the image Last.fm reported.
func TestResolverPrefersTheDerivedThumbnail(t *testing.T) {
	resolver := artwork.Resolver{
		Derived: func(path string) (string, bool) {
			if path != "https://www.youtube.com/watch?v=dQw4w9WgXcQ" {
				return "", false
			}
			return "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg", true
		},
		LastFM: lastFMReturning(t, `{"track":{"url":"https://www.last.fm/music/A/_/T","album":{"image":[{"#text":"https://img/lastfm.jpg"}]}}}`),
	}
	info, err := finalAnswer(context.Background(), resolver, artwork.Request{
		Path:   "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		Artist: "A",
		Title:  "T",
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if info.Image != "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg" {
		t.Errorf("Image = %q; want the derived thumbnail", info.Image)
	}
}

// TestResolverDerivedTierDoesNotMoveTheLinks pins the thing that must not change
// when a track gains a thumbnail: the pages are the same ones it would have
// had with no derived source at all.
func TestResolverDerivedTierDoesNotMoveTheLinks(t *testing.T) {
	body := `{"track":{"url":"https://www.last.fm/music/A/_/T","artist":{"url":"https://www.last.fm/music/A"},"album":{"image":[{"#text":"https://img/lastfm.jpg"}]}}}`
	request := artwork.Request{Path: "https://www.youtube.com/watch?v=dQw4w9WgXcQ", Artist: "A", Title: "T"}

	without, err := finalAnswer(context.Background(), artwork.Resolver{LastFM: lastFMReturning(t, body)}, request)
	if err != nil {
		t.Fatalf("Resolve() without a derived source error = %v", err)
	}
	with, err := finalAnswer(context.Background(), artwork.Resolver{
		Derived: func(string) (string, bool) {
			return "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg", true
		},
		LastFM: lastFMReturning(t, body),
	}, request)
	if err != nil {
		t.Fatalf("Resolve() with a derived source error = %v", err)
	}
	if with.TrackURL != without.TrackURL || with.ArtistURL != without.ArtistURL {
		t.Errorf("the derived tier moved a link: %+v vs %+v", with, without)
	}
	if with.Image == without.Image {
		t.Errorf("the derived tier changed nothing; Image = %q in both", with.Image)
	}
}

// TestResolverDerivedTierShortCircuitsThePlayer pins the cost rule: a path the
// derived source answers must not also cost a round trip.
//
// The stubbed reader counts what it was asked, because whether the player tier
// ran is not a property of the merged answer — the derived thumbnail wins the
// image either way, so the count is the only place the short-circuit shows. It
// is a reader on the player's own seam rather than a second Source behind it:
// the tier is one concrete type now, and the seam it already carries is enough
// to see whether it was consulted.
func TestResolverDerivedTierShortCircuitsThePlayer(t *testing.T) {
	const path = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
	asked := 0
	player := &artwork.Player{State: func(context.Context, string) (cliampipc.Snapshot, error) {
		asked++
		return snapshotOf(path, "https://i.scdn.co/image/x"), nil
	}}
	resolver := artwork.Resolver{
		Derived: func(string) (string, bool) {
			return "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg", true
		},
		Player: player,
		LastFM: artwork.NewLastFM(""),
	}
	if _, err := finalAnswer(context.Background(), resolver, artwork.Request{Path: path}); err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if asked != 0 {
		t.Errorf("the player was asked %d times after the derived source answered; want 0", asked)
	}
}

// TestResolverPlayerImageDoesNotShadowTheLinks is the regression this whole design
// exists to prevent. A whole-source precedence would let the player's image
// carry the answer with it and drop both Last.fm pages, which costs Spotify and
// Mixcloud their exact track and artist links the moment they gained artwork.
//
// It also carries the spec's third named test — that source 3 always runs, even
// when an image came from elsewhere. The two asserted URLs exist nowhere but in
// the stub server's body, so a resolvable TrackURL is itself the proof that the
// Last.fm request was issued; there is no second thing to assert.
func TestResolverPlayerImageDoesNotShadowTheLinks(t *testing.T) {
	resolver := artwork.Resolver{
		Player: playerAnswering(snapshotOf("spotify:track:abc", "https://i.scdn.co/image/x")),
		LastFM: lastFMReturning(t, `{"track":{"url":"https://www.last.fm/music/A/_/T","artist":{"url":"https://www.last.fm/music/A"}}}`),
	}
	info, err := finalAnswer(context.Background(), resolver, artwork.Request{Path: "spotify:track:abc", Artist: "A", Title: "T"})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if info.Image != "https://i.scdn.co/image/x" {
		t.Errorf("Image = %q; want the player's artwork", info.Image)
	}
	if info.TrackURL != "https://www.last.fm/music/A/_/T" {
		t.Errorf("TrackURL = %q; the player's image shadowed the Last.fm page", info.TrackURL)
	}
	if info.ArtistURL != "https://www.last.fm/music/A" {
		t.Errorf("ArtistURL = %q; the player's image shadowed the Last.fm artist page", info.ArtistURL)
	}
}

// TestResolverPlayerImageSurvivesALastFMFailure pins the merge under failure. The
// artwork does not depend on Last.fm, so a transient Last.fm error must cost
// the links rather than the image. The consequence is deliberate and is worth
// knowing: the daemon publishes what it was given, so artworkInfo.Image is no
// longer empty and the fifteen-second retry that used to recover the links
// stops until the track changes.
func TestResolverPlayerImageSurvivesALastFMFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer server.Close()
	lastfm := artwork.NewLastFM("key", artwork.WithEndpoint(server.URL), artwork.WithHTTPClient(server.Client()))

	resolver := artwork.Resolver{
		Player: playerAnswering(snapshotOf("spotify:track:abc", "https://i.scdn.co/image/x")),
		LastFM: lastfm,
	}
	info, err := finalAnswer(context.Background(), resolver, artwork.Request{Path: "spotify:track:abc", Artist: "A", Title: "T"})
	if err == nil {
		t.Fatal("Resolve() error = nil; want the Last.fm failure reported")
	}
	if info.Image != "https://i.scdn.co/image/x" {
		t.Errorf("Image = %q; want the player's artwork despite the Last.fm failure", info.Image)
	}
}

// TestResolverIsUngatedByTheAPIKey pins the shape of the keyless card. Neither new
// tier consults the key, so a daemon with none still gains both.
func TestResolverIsUngatedByTheAPIKey(t *testing.T) {
	request := artwork.Request{Path: "spotify:track:abc", Artist: "A", Title: "T"}

	derived := artwork.Resolver{
		Derived: func(string) (string, bool) {
			return "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg", true
		},
		LastFM: artwork.NewLastFM(""),
	}
	info, err := finalAnswer(context.Background(), derived, request)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if info.Image == "" {
		t.Error("the derived tier did not fire without an API key")
	}

	player := artwork.Resolver{
		Player: playerAnswering(snapshotOf("spotify:track:abc", "https://i.scdn.co/image/x")),
		LastFM: artwork.NewLastFM(""),
	}
	info, err = finalAnswer(context.Background(), player, request)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if info.Image == "" {
		t.Error("the player tier did not fire without an API key")
	}
	if info.TrackURL != "" || info.ArtistURL != "" {
		t.Errorf("a keyless resolver produced links: %+v", info)
	}
}

// TestResolverReportsTheDerivedThumbnailBeforeAskingLastFM pins why the report
// is staged rather than returned once. The derived thumbnail is a parse of the
// playback path and nothing else, so it is known before the request is made —
// and on the paths that supply one, the card does not render Last.fm's answer
// at all, because the provider link outranks both Last.fm pages. So a merge
// that returned only when Last.fm answered held a free answer behind a request
// that changed nothing, which is the fallback asset showing for as long as the
// round trip takes.
//
// The server records how many reports had happened when it was asked, which is
// the only place the order of the two is observable.
func TestResolverReportsTheDerivedThumbnailBeforeAskingLastFM(t *testing.T) {
	var mu sync.Mutex
	var reports []artwork.TrackInfo
	reportsWhenAsked := -1
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reportsWhenAsked = len(reports)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"track":{"url":"https://www.last.fm/music/A/_/T","artist":{"url":"https://www.last.fm/music/A"}}}`))
	}))
	t.Cleanup(server.Close)

	const thumbnail = "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg"
	resolver := artwork.Resolver{
		Derived: func(string) (string, bool) { return thumbnail, true },
		LastFM:  artwork.NewLastFM("key", artwork.WithEndpoint(server.URL), artwork.WithHTTPClient(server.Client())),
	}
	resolver.Resolve(context.Background(), artwork.Request{
		Path: "https://www.youtube.com/watch?v=dQw4w9WgXcQ", Artist: "A", Title: "T",
	}, func(info artwork.TrackInfo, _ error) {
		mu.Lock()
		defer mu.Unlock()
		reports = append(reports, info)
	})

	mu.Lock()
	defer mu.Unlock()
	if reportsWhenAsked != 1 {
		t.Errorf("Last.fm was asked after %d reports; want the thumbnail reported before the request, so 1", reportsWhenAsked)
	}
	if len(reports) != 2 {
		t.Fatalf("Resolve() reported %d times; want the thumbnail first and the merge second", len(reports))
	}
	if reports[0].Image != thumbnail || reports[0].TrackURL != "" {
		t.Errorf("first report = %+v; want the thumbnail with no pages yet", reports[0])
	}
	if reports[1].Image != thumbnail || reports[1].TrackURL != "https://www.last.fm/music/A/_/T" {
		t.Errorf("last report = %+v; want the thumbnail and both pages", reports[1])
	}
}

// TestResolverReportsOnceWhenNoSourceIsFree pins the other half of the staging
// rule. A path no free source answers has nothing to publish early, so it is
// reported once: two reports there would put a second activity on the wire
// carrying the card the first one already sent.
//
// The player deliberately stays behind Last.fm rather than moving ahead of it.
// It is consulted for every path, and a daemon whose socket is wedged holds it
// for its whole timeout, so asking it first would delay every track's artwork
// by that timeout to save a round trip on the paths that have one.
func TestResolverReportsOnceWhenNoSourceIsFree(t *testing.T) {
	reports := 0
	resolver := artwork.Resolver{
		Player: playerAnswering(snapshotOf("spotify:track:abc", "https://i.scdn.co/image/x")),
		LastFM: lastFMReturning(t, `{"track":{"url":"https://www.last.fm/music/A/_/T","artist":{"url":"https://www.last.fm/music/A"}}}`),
	}
	resolver.Resolve(context.Background(), artwork.Request{Path: "spotify:track:abc", Artist: "A", Title: "T"}, func(artwork.TrackInfo, error) {
		reports++
	})
	if reports != 1 {
		t.Errorf("Resolve() reported %d times for a path no free source answers; want 1", reports)
	}
}

// A covered request is the reason this lookup exists: the provider owns both
// pages the card renders and the snapshot already carries a publishable cover,
// so Last.fm could change nothing. The request count is the assertion — the
// merged answer would look the same either way, because the provider links and
// the cover both outrank Last.fm.
func TestResolverCoveredSkipsLastFMAndUsesTheSnapshotCover(t *testing.T) {
	const cover = "https://i.scdn.co/image/x"
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write([]byte(`{"track":{"url":"https://www.last.fm/music/A/_/T","artist":{"url":"https://www.last.fm/music/A"}}}`))
	}))
	defer server.Close()

	reports := 0
	resolver := artwork.Resolver{
		LastFM: artwork.NewLastFM("key", artwork.WithEndpoint(server.URL), artwork.WithHTTPClient(server.Client())),
	}
	resolver.Resolve(context.Background(), artwork.Request{
		Path:        "spotify:track:abc",
		Artist:      "A",
		Title:       "T",
		AlbumArtURL: cover,
		Covered:     true,
	}, func(info artwork.TrackInfo, err error) {
		reports++
		if err != nil {
			t.Errorf("Resolve() error = %v; a covered lookup must not fail", err)
		}
		if info.Image != cover {
			t.Errorf("Image = %q; want the snapshot cover", info.Image)
		}
		if info.TrackURL != "" || info.ArtistURL != "" {
			t.Errorf("links = %+v; want no Last.fm pages on a covered lookup", info)
		}
	})
	if requests != 0 {
		t.Errorf("Last.fm requests = %d; want 0 for a covered track", requests)
	}
	if reports != 1 {
		t.Errorf("reports = %d; want 1", reports)
	}
}

// A derived thumbnail is free, so a covered video path reports it without a
// request even when the snapshot carries no cover.
func TestResolverCoveredSkipsLastFMAndUsesTheDerivedThumbnail(t *testing.T) {
	const thumbnail = "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg"
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write([]byte(`{"track":{"url":"https://www.last.fm/music/A/_/T"}}`))
	}))
	defer server.Close()

	resolver := artwork.Resolver{
		Derived: func(string) (string, bool) { return thumbnail, true },
		LastFM:  artwork.NewLastFM("key", artwork.WithEndpoint(server.URL), artwork.WithHTTPClient(server.Client())),
	}
	info, err := finalAnswer(context.Background(), resolver, artwork.Request{
		Path:    "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		Artist:  "A",
		Title:   "T",
		Covered: true,
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if requests != 0 {
		t.Errorf("Last.fm requests = %d; want 0 for a covered video", requests)
	}
	if info.Image != thumbnail {
		t.Errorf("Image = %q; want the derived thumbnail", info.Image)
	}
}

// Covered is a hint the resolver verifies rather than a command it obeys. A
// caller that marks a request covered but supplies no usable image must still
// get the normal lookup, or the card would publish with no picture and no
// explanation.
func TestResolverCoveredWithoutAnImageFallsBackToLastFM(t *testing.T) {
	cases := []struct {
		name string
		art  string
	}{
		{"empty cover", ""},
		{"refused host", "https://podcast.example.com/cover.jpg"},
		{"insecure cover", "http://i.scdn.co/image/x"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				_, _ = w.Write([]byte(`{"track":{"url":"https://www.last.fm/music/A/_/T"}}`))
			}))
			defer server.Close()

			resolver := artwork.Resolver{
				LastFM: artwork.NewLastFM("key", artwork.WithEndpoint(server.URL), artwork.WithHTTPClient(server.Client())),
			}
			info, err := finalAnswer(context.Background(), resolver, artwork.Request{
				Path:        "spotify:track:abc",
				Artist:      "A",
				Title:       "T",
				AlbumArtURL: testCase.art,
				Covered:     true,
			})
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}
			if requests != 1 {
				t.Errorf("Last.fm requests = %d; want the fallback lookup", requests)
			}
			if info.TrackURL != "https://www.last.fm/music/A/_/T" {
				t.Errorf("TrackURL = %q; want the fallback page", info.TrackURL)
			}
		})
	}
}

// musicBrainzResidue serves one exact search result and one existing front
// cover, and counts every request it saw. The identifiers are the ones the
// tests below assert on.
func musicBrainzResidue(t *testing.T) (resolver *artwork.MusicBrainz, baseURL string, requests *int) {
	t.Helper()
	count := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		if r.Method == http.MethodHead {
			w.Header().Set("Location", "https://archive.org/download/cover.jpg")
			w.WriteHeader(http.StatusTemporaryRedirect)
			return
		}
		_, _ = w.Write([]byte(`{"recordings":[{"id":"00000000-0000-0000-0000-000000000003","score":100,"title":"T","artist-credit":[{"artist":{"id":"00000000-0000-0000-0000-000000000004"}}],"releases":[{"release-group":{"id":"00000000-0000-0000-0000-000000000006","primary-type":"Album"}}]}]}`))
	}))
	t.Cleanup(server.Close)
	return artwork.NewMusicBrainz(
		artwork.WithMusicBrainzEndpoint(server.URL+"/"),
		artwork.WithCoverArtEndpoint(server.URL+"/"),
		artwork.WithMusicBrainzClient(server.Client()),
		artwork.WithMusicBrainzInterval(0),
	), server.URL, &count
}

// A track no provider page covers is the residue this lookup exists for: a
// keyless install gets the recording and artist pages and an album-level cover
// from one search and one cover check, and the answer names MusicBrainz so the
// card's button can say where it goes.
func TestResolverUsesMusicBrainzForAKeylessResidueTrack(t *testing.T) {
	musicBrainz, baseURL, requests := musicBrainzResidue(t)
	resolver := artwork.Resolver{
		LastFM:      artwork.NewLastFM(""),
		MusicBrainz: musicBrainz,
	}
	info, err := finalAnswer(context.Background(), resolver, artwork.Request{
		Path: "/music/local.flac", Artist: "A", Title: "T",
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if info.TrackURL != "https://musicbrainz.org/recording/00000000-0000-0000-0000-000000000003" {
		t.Errorf("TrackURL = %q; want the recording page", info.TrackURL)
	}
	if info.ArtistURL != "https://musicbrainz.org/artist/00000000-0000-0000-0000-000000000004" {
		t.Errorf("ArtistURL = %q; want the artist page", info.ArtistURL)
	}
	wantCover := baseURL + "/release-group/00000000-0000-0000-0000-000000000006/front-500"
	if info.Image != wantCover {
		t.Errorf("Image = %q; want %q", info.Image, wantCover)
	}
	if info.Source != artwork.SourceMusicBrainz {
		t.Errorf("Source = %q; want %q", info.Source, artwork.SourceMusicBrainz)
	}
	if *requests != 2 {
		t.Errorf("requests = %d; want one search and one cover check", *requests)
	}
}

// A configured Last.fm key that the provider refuses is a failed lookup, not
// the end of the card: the resolver still asks MusicBrainz, keeps the pages and
// cover it finds, and reports the Last.fm failure beside them so the daemon can
// log it. This is the fall-through #108's error handling exists for.
func TestResolverFallsThroughToMusicBrainzWhenLastFMFails(t *testing.T) {
	lastFM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(lastFM.Close)
	musicBrainz, baseURL, requests := musicBrainzResidue(t)

	resolver := artwork.Resolver{
		LastFM: artwork.NewLastFM("key",
			artwork.WithEndpoint(lastFM.URL),
			artwork.WithHTTPClient(lastFM.Client()),
		),
		MusicBrainz: musicBrainz,
	}
	info, err := finalAnswer(context.Background(), resolver, artwork.Request{
		Path: "/music/local.flac", Artist: "A", Title: "T",
	})
	if err == nil {
		t.Fatal("Resolve() error = nil; want the Last.fm refusal reported")
	}
	if info.TrackURL == "" || info.ArtistURL == "" {
		t.Errorf("links = %+v; want the MusicBrainz pages despite the failure", info)
	}
	if info.Image != baseURL+"/release-group/00000000-0000-0000-0000-000000000006/front-500" {
		t.Errorf("Image = %q; want the MusicBrainz cover", info.Image)
	}
	if info.Source != artwork.SourceMusicBrainz {
		t.Errorf("Source = %q; want %q", info.Source, artwork.SourceMusicBrainz)
	}
	if *requests != 2 {
		t.Errorf("requests = %d; want the fallback lookup to run", *requests)
	}
}

// A complete card is not a residue. A covered request and a track whose player
// already supplied a publishable cover both reach the report without asking
// MusicBrainz at all, which is what keeps the lookup off every track.
func TestResolverSkipsMusicBrainzWhenTheCardIsAlreadyComplete(t *testing.T) {
	const cover = "https://i.scdn.co/image/x"

	t.Run("a covered request", func(t *testing.T) {
		musicBrainz, _, requests := musicBrainzResidue(t)
		resolver := artwork.Resolver{MusicBrainz: musicBrainz}
		info, err := finalAnswer(context.Background(), resolver, artwork.Request{
			Path:        "spotify:track:4uLU6hMCjMI75M1A2tKUQC",
			Artist:      "A",
			Title:       "T",
			AlbumArtURL: cover,
			Covered:     true,
		})
		if err != nil {
			t.Fatalf("Resolve() error = %v", err)
		}
		if info.Image != cover {
			t.Errorf("Image = %q; want the snapshot cover", info.Image)
		}
		if *requests != 0 {
			t.Errorf("MusicBrainz requests = %d; want 0", *requests)
		}
	})

	t.Run("the player supplied the cover", func(t *testing.T) {
		musicBrainz, _, requests := musicBrainzResidue(t)
		resolver := artwork.Resolver{
			Player:      playerAnswering(snapshotOf("/music/local.flac", cover)),
			LastFM:      artwork.NewLastFM(""),
			MusicBrainz: musicBrainz,
		}
		info, err := finalAnswer(context.Background(), resolver, artwork.Request{
			Path: "/music/local.flac", Artist: "A", Title: "T",
		})
		if err != nil {
			t.Fatalf("Resolve() error = %v", err)
		}
		if info.Image != cover {
			t.Errorf("Image = %q; want the player's cover", info.Image)
		}
		if *requests != 0 {
			t.Errorf("MusicBrainz requests = %d; want 0", *requests)
		}
	})
}

// A provider track with no image is the one residue left on that path: its
// pages are already the provider's, so MusicBrainz must not displace them, but
// the card still has no picture and the album-level cover is better than the
// static asset.
func TestResolverDoesNotDisplaceAProviderPageWithMusicBrainz(t *testing.T) {
	const path = "spotify:track:4uLU6hMCjMI75M1A2tKUQC"
	musicBrainz, baseURL, requests := musicBrainzResidue(t)
	resolver := artwork.Resolver{
		LastFM:      artwork.NewLastFM(""),
		MusicBrainz: musicBrainz,
	}
	info, err := finalAnswer(context.Background(), resolver, artwork.Request{
		Path: path, Artist: "A", Title: "T",
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if info.TrackURL != "" || info.ArtistURL != "" || info.Source != "" {
		t.Errorf("links = %+v; want the provider's pages untouched", info)
	}
	if info.Image != baseURL+"/release-group/00000000-0000-0000-0000-000000000006/front-500" {
		t.Errorf("Image = %q; want the MusicBrainz cover", info.Image)
	}
	if *requests != 2 {
		t.Errorf("requests = %d; want the cover lookup", *requests)
	}
}

// soundCloudAnswering serves one oEmbed answer at the status and body a test
// chooses, and counts every request it saw.
func soundCloudAnswering(t *testing.T, status int, body string) (resolver *artwork.SoundCloud, requests *int) {
	t.Helper()
	count := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return artwork.NewSoundCloud(
		artwork.WithSoundCloudEndpoint(server.URL),
		artwork.WithSoundCloudClient(server.Client()),
	), &count
}

// A SoundCloud track's own cover is the provider's art, so it outranks both
// catalog images and leaves MusicBrainz with nothing to do. This is the whole
// point of the source: the card no longer depends on the residue lookup.
func TestResolverPrefersSoundCloudArtworkOverTheCatalogs(t *testing.T) {
	const cover = "https://i1.sndcdn.com/artworks-abc-t500x500.jpg"
	soundCloud, soundCloudRequests := soundCloudAnswering(t, http.StatusOK,
		`{"thumbnail_url":"`+cover+`"}`)
	musicBrainz, _, musicBrainzRequests := musicBrainzResidue(t)
	resolver := artwork.Resolver{
		LastFM:      lastFMReturning(t, `{"track":{"url":"https://www.last.fm/music/A/_/T","album":{"image":[{"#text":"https://img/lastfm.jpg"}]}}}`),
		SoundCloud:  soundCloud,
		MusicBrainz: musicBrainz,
	}
	info, err := finalAnswer(context.Background(), resolver, artwork.Request{
		Path: "https://soundcloud.com/artist/song", Artist: "A", Title: "T",
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if info.Image != cover {
		t.Errorf("Image = %q; want the SoundCloud cover", info.Image)
	}
	if *musicBrainzRequests != 0 {
		t.Errorf("MusicBrainz requests = %d; want 0 once the provider answered", *musicBrainzRequests)
	}
	if *soundCloudRequests != 1 {
		t.Errorf("SoundCloud requests = %d; want 1", *soundCloudRequests)
	}
}

// A SoundCloud track its own document cannot cover is exactly the residue
// MusicBrainz still exists for: the provider was asked first and answered
// with no image, so the catalog fallback runs.
func TestResolverFallsBackToMusicBrainzWithoutSoundCloudArtwork(t *testing.T) {
	soundCloud, soundCloudRequests := soundCloudAnswering(t, http.StatusNotFound, "")
	musicBrainz, baseURL, musicBrainzRequests := musicBrainzResidue(t)
	resolver := artwork.Resolver{
		LastFM:      artwork.NewLastFM(""),
		SoundCloud:  soundCloud,
		MusicBrainz: musicBrainz,
	}
	info, err := finalAnswer(context.Background(), resolver, artwork.Request{
		Path: "https://soundcloud.com/artist/song", Artist: "A", Title: "T",
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	want := baseURL + "/release-group/00000000-0000-0000-0000-000000000006/front-500"
	if info.Image != want {
		t.Errorf("Image = %q; want the MusicBrainz fallback %q", info.Image, want)
	}
	if *soundCloudRequests != 1 {
		t.Errorf("SoundCloud requests = %d; want the provider asked first", *soundCloudRequests)
	}
	if *musicBrainzRequests != 2 {
		t.Errorf("MusicBrainz requests = %d; want the fallback lookup", *musicBrainzRequests)
	}
}

// A refused SoundCloud request is a failure beside the answer, not the end of
// the card: the pages and the catalog fallback still publish.
func TestResolverReportsASoundCloudFailureAndKeepsTheAnswer(t *testing.T) {
	soundCloud, _ := soundCloudAnswering(t, http.StatusServiceUnavailable, "")
	musicBrainz, baseURL, requests := musicBrainzResidue(t)
	resolver := artwork.Resolver{
		LastFM:      lastFMReturning(t, `{"track":{"url":"https://www.last.fm/music/A/_/T","artist":{"url":"https://www.last.fm/music/A"}}}`),
		SoundCloud:  soundCloud,
		MusicBrainz: musicBrainz,
	}
	info, err := finalAnswer(context.Background(), resolver, artwork.Request{
		Path: "https://soundcloud.com/artist/song", Artist: "A", Title: "T",
	})
	if err == nil || !strings.Contains(err.Error(), "SoundCloud returned HTTP 503") {
		t.Fatalf("Resolve() error = %v; want the provider named", err)
	}
	if info.TrackURL != "https://www.last.fm/music/A/_/T" || info.ArtistURL != "https://www.last.fm/music/A" {
		t.Errorf("links = %+v; want the Last.fm pages kept", info)
	}
	if info.Image != baseURL+"/release-group/00000000-0000-0000-0000-000000000006/front-500" {
		t.Errorf("Image = %q; want the catalog fallback", info.Image)
	}
	if *requests != 2 {
		t.Errorf("MusicBrainz requests = %d; want the fallback lookup", *requests)
	}
}

// A cover the player already supplied is free and exact, so the SoundCloud
// document is not asked about at all.
func TestResolverDoesNotAskSoundCloudWhenThePlayerSuppliedTheCover(t *testing.T) {
	const cover = "https://i1.sndcdn.com/artworks-player-t500x500.jpg"
	soundCloud, requests := soundCloudAnswering(t, http.StatusOK,
		`{"thumbnail_url":"https://i1.sndcdn.com/artworks-document-t500x500.jpg"}`)
	resolver := artwork.Resolver{
		Player:     playerAnswering(snapshotOf("https://soundcloud.com/artist/song", cover)),
		LastFM:     artwork.NewLastFM(""),
		SoundCloud: soundCloud,
	}
	info, err := finalAnswer(context.Background(), resolver, artwork.Request{
		Path: "https://soundcloud.com/artist/song", Artist: "A", Title: "T",
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if info.Image != cover {
		t.Errorf("Image = %q; want the player's cover", info.Image)
	}
	if *requests != 0 {
		t.Errorf("SoundCloud requests = %d; want 0 when the player already answered", *requests)
	}
}
