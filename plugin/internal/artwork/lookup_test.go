package artwork

// This file tests the incremental lookup: Begin reports a free answer at once,
// every Step makes at most one provider request, pacing is returned as a Wait
// for the caller's timer instead of sleeping, and the merged answer matches the
// blocking resolver.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/provider"
)

type scriptedFetcher struct {
	mu       sync.Mutex
	requests []FetchRequest
	respond  func(FetchRequest) (FetchResponse, error)
}

func (f *scriptedFetcher) Fetch(_ context.Context, request FetchRequest) (FetchResponse, error) {
	f.mu.Lock()
	f.requests = append(f.requests, request)
	f.mu.Unlock()
	if f.respond != nil {
		return f.respond(request)
	}
	return FetchResponse{Status: 200}, nil
}

func (f *scriptedFetcher) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func runIncremental(t *testing.T, lookup *Lookup, now func() time.Time) (reports []TrackInfo, finalErr error, waited bool) {
	t.Helper()
	for step := 0; step < 100; step++ {
		result := lookup.Step()
		if result.Report {
			reports = append(reports, result.Info)
			if result.Done {
				return reports, result.Err, waited
			}
		}
		if result.Wait > 0 {
			waited = true
			if now != nil {
				now()
			}
			continue
		}
		if result.Done {
			return reports, result.Err, waited
		}
	}
	t.Fatal("lookup did not finish within 100 steps")
	return nil, nil, false
}

func lastFMFetcher(body string) *scriptedFetcher {
	return &scriptedFetcher{respond: func(FetchRequest) (FetchResponse, error) {
		return FetchResponse{Status: 200, Body: []byte(body)}, nil
	}}
}

func TestLookupReportsDerivedThumbnailBeforeRequesting(t *testing.T) {
	fetcher := lastFMFetcher(`{"track":{"url":"https://www.last.fm/music/A/_/T","artist":{"url":"https://www.last.fm/music/A"}}}`)
	const thumbnail = "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg"
	resolver := Resolver{
		Derived: func(string) (string, bool) { return thumbnail, true },
		LastFM:  NewLastFM("key", WithLastFMFetcher(fetcher)),
	}
	lookup, begin := resolver.Begin(Request{
		Path: "https://www.youtube.com/watch?v=dQw4w9WgXcQ", Artist: "A", Title: "T",
	})
	if !begin.Report || begin.Done || begin.Info.Image != thumbnail || begin.Info.TrackURL != "" {
		t.Fatalf("Begin() = %+v, want immediate thumbnail report before any request", begin)
	}
	if fetcher.count() != 0 {
		t.Fatalf("Begin made %d requests, want 0", fetcher.count())
	}
	reports, err, _ := runIncremental(t, lookup, nil)
	if err != nil {
		t.Fatalf("lookup error = %v", err)
	}
	if len(reports) != 1 {
		t.Fatalf("Step reports = %d, want one merged report", len(reports))
	}
	got := reports[0]
	if got.Image != thumbnail || got.TrackURL != "https://www.last.fm/music/A/_/T" || got.ArtistURL != "https://www.last.fm/music/A" {
		t.Fatalf("merged report = %+v", got)
	}
	if fetcher.count() != 1 {
		t.Fatalf("requests = %d, want 1 Last.fm request", fetcher.count())
	}
}

func TestLookupCoveredPublishesWithoutRequests(t *testing.T) {
	cover := "https://i.scdn.co/image/x"
	thumbnail := "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg"
	cases := []struct {
		name    string
		derived string
		request Request
		want    string
	}{
		{"snapshot cover", "", Request{Path: "spotify:track:abc", Artist: "A", Title: "T", AlbumArtURL: cover, Covered: true}, cover},
		{"derived thumbnail", thumbnail, Request{Path: "https://www.youtube.com/watch?v=dQw4w9WgXcQ", Artist: "A", Title: "T", Covered: true}, thumbnail},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fetcher := lastFMFetcher(`{"track":{"url":"https://www.last.fm/music/A/_/T"}}`)
			resolver := Resolver{
				Derived: func(string) (string, bool) {
					if testCase.derived == "" {
						return "", false
					}
					return testCase.derived, true
				},
				LastFM: NewLastFM("key", WithLastFMFetcher(fetcher)),
			}
			lookup, begin := resolver.Begin(testCase.request)
			if !begin.Report || !begin.Done || begin.Info.Image != testCase.want || begin.Info.TrackURL != "" || begin.Err != nil {
				t.Fatalf("Begin() = %+v, want covered answer %q", begin, testCase.want)
			}
			if fetcher.count() != 0 {
				t.Fatalf("covered lookup made %d requests, want 0", fetcher.count())
			}
			_ = lookup
		})
	}
}

func TestLookupSkipCatalogReportsWithoutRequests(t *testing.T) {
	fetcher := lastFMFetcher(`{"track":{"url":"https://www.last.fm/music/A/_/T"}}`)
	resolver := Resolver{
		LastFM: NewLastFM("key", WithLastFMFetcher(fetcher)),
		MusicBrainz: NewMusicBrainz(
			WithMusicBrainzFetcher(fetcher),
			WithMusicBrainzInterval(0),
			WithMusicBrainzSingleAttempt(),
		),
	}
	lookup, begin := resolver.Begin(Request{
		Path: "https://stream.example/live.mp3", Title: "Gen 98.7 FM", SkipCatalog: true,
	})
	if !begin.Report || !begin.Done || begin.Info != (TrackInfo{}) || begin.Err != nil {
		t.Fatalf("Begin() = %+v, want an empty answer with no catalog lookup", begin)
	}
	if fetcher.count() != 0 {
		t.Fatalf("Begin made %d requests, want 0", fetcher.count())
	}
	_ = lookup
}

func TestLookupCoveredWithoutImageFallsBack(t *testing.T) {
	for _, artworkURL := range []string{"", "https://podcast.example.com/cover.jpg", "http://i.scdn.co/image/x"} {
		fetcher := lastFMFetcher(`{"track":{"url":"https://www.last.fm/music/A/_/T"}}`)
		resolver := Resolver{LastFM: NewLastFM("key", WithLastFMFetcher(fetcher))}
		lookup, begin := resolver.Begin(Request{
			Path: "spotify:track:abc", Artist: "A", Title: "T", AlbumArtURL: artworkURL, Covered: true,
		})
		if begin.Done {
			t.Fatalf("Begin() for unusable cover %q finished early", artworkURL)
		}
		reports, err, _ := runIncremental(t, lookup, nil)
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if len(reports) != 1 || reports[0].TrackURL != "https://www.last.fm/music/A/_/T" {
			t.Fatalf("fallback report = %+v", reports)
		}
		if fetcher.count() != 1 {
			t.Fatalf("requests = %d, want one fallback Last.fm request", fetcher.count())
		}
	}
}

func TestLookupMakesAtMostOneRequestPerStep(t *testing.T) {
	fetcher := &scriptedFetcher{respond: func(request FetchRequest) (FetchResponse, error) {
		switch {
		case strings.Contains(request.URL, "ws.audioscrobbler.com"):
			return FetchResponse{Status: 200, Body: []byte(`{"track":{"url":"https://www.last.fm/music/A/_/T","artist":{"url":"https://www.last.fm/music/A"}}}`)}, nil
		case request.URL == "https://provider.example/track":
			return FetchResponse{Status: 200}, nil
		case request.Method == "HEAD":
			return FetchResponse{Status: 404}, nil
		default:
			return FetchResponse{Status: 200, Body: []byte(`{"recordings":[]}`)}, nil
		}
	}}
	source := &fakeProviderSource{resolve: func(ctx context.Context, _ Request, _ provider.Target) (ProviderResult, error) {
		response, err := fetcher.Fetch(ctx, FetchRequest{Method: "GET", URL: "https://provider.example/track"})
		if err != nil {
			return ProviderResult{}, err
		}
		if response.Status != 200 {
			return ProviderResult{}, errors.New("provider source request failed")
		}
		return ProviderResult{Image: providerArtworkImage}, nil
	}}
	now := time.Unix(100, 0)
	resolver := Resolver{
		LastFM:          NewLastFM("key", WithLastFMFetcher(fetcher)),
		ProviderSources: []ProviderSource{source},
		MusicBrainz: NewMusicBrainz(
			WithMusicBrainzFetcher(fetcher),
			WithMusicBrainzInterval(0),
			WithMusicBrainzSingleAttempt(),
			WithMusicBrainzClock(func() time.Time { return now }),
		),
	}
	lookup, begin := resolver.Begin(Request{Path: "/music/song.flac", Artist: "A", Title: "T"})
	if begin.Report {
		t.Fatalf("Begin() unexpectedly reported %+v", begin)
	}
	previous := fetcher.count()
	for step := 0; step < 100; step++ {
		result := lookup.Step()
		current := fetcher.count()
		if current-previous > 1 {
			t.Fatalf("Step %d made %d requests, want at most 1", step, current-previous)
		}
		previous = current
		if result.Wait > 0 {
			continue
		}
		if result.Done {
			if result.Err != nil {
				t.Fatalf("lookup error = %v", result.Err)
			}
			if result.Info.Image != providerArtworkImage {
				t.Fatalf("Image = %q, want provider artwork", result.Info.Image)
			}
			return
		}
	}
	t.Fatal("lookup did not finish")
}

// The incremental lookup applies the same provider-page rule as the blocking
// resolver: a route-less provider gains the exact MusicBrainz artist page, while
// a provider with an artist search route keeps both catalog pages out of the
// answer and still uses the MusicBrainz cover.
func TestLookupFillsOnlyRouteLessProviderArtistFromMusicBrainz(t *testing.T) {
	cases := []struct {
		name       string
		path       string
		wantArtist string
	}{
		{"Tidal", "tidal://track/123456789", "https://musicbrainz.org/artist/00000000-0000-0000-0000-000000000004"},
		{"Spotify", "spotify:track:4uLU6hMCjMI75M1A2tKUQC", ""},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fetcher := &scriptedFetcher{respond: func(request FetchRequest) (FetchResponse, error) {
				if request.Method == "HEAD" {
					return FetchResponse{Status: 200}, nil
				}
				return FetchResponse{Status: 200, Body: []byte(`{"recordings":[{"id":"00000000-0000-0000-0000-000000000003","score":100,"title":"T","artist-credit":[{"artist":{"id":"00000000-0000-0000-0000-000000000004"}}],"releases":[{"release-group":{"id":"00000000-0000-0000-0000-000000000006","primary-type":"Album"}}]}]}`)}, nil
			}}
			resolver := Resolver{MusicBrainz: NewMusicBrainz(
				WithMusicBrainzFetcher(fetcher),
				WithMusicBrainzInterval(0),
				WithMusicBrainzSingleAttempt(),
			)}
			lookup, _ := resolver.Begin(Request{Path: testCase.path, Artist: "A", Title: "T"})
			reports, err, _ := runIncremental(t, lookup, nil)
			if err != nil {
				t.Fatalf("lookup error = %v", err)
			}
			if len(reports) != 1 {
				t.Fatalf("reports = %d, want 1", len(reports))
			}
			if reports[0].TrackURL != "" {
				t.Errorf("TrackURL = %q; want no catalog recording page", reports[0].TrackURL)
			}
			if reports[0].ArtistURL != testCase.wantArtist {
				t.Errorf("ArtistURL = %q; want %q", reports[0].ArtistURL, testCase.wantArtist)
			}
			if !strings.HasSuffix(reports[0].Image, "/front-500") {
				t.Errorf("Image = %q; want the MusicBrainz cover", reports[0].Image)
			}
			if fetcher.count() != 2 {
				t.Errorf("requests = %d; want one search and one cover check", fetcher.count())
			}
		})
	}
}

func TestLookupWaitsForMusicBrainzPacing(t *testing.T) {
	now := time.Unix(100, 0)
	fetcher := &scriptedFetcher{respond: func(request FetchRequest) (FetchResponse, error) {
		if request.Method == "HEAD" {
			return FetchResponse{Status: 200}, nil
		}
		return FetchResponse{Status: 200, Body: []byte(`{"recordings":[{"id":"00000000-0000-0000-0000-000000000003","score":100,"title":"T","artist-credit":[{"artist":{"id":"00000000-0000-0000-0000-000000000004"}}],"releases":[{"release-group":{"id":"00000000-0000-0000-0000-000000000006","primary-type":"Album"}}]}]}`)}, nil
	}}
	musicBrainz := NewMusicBrainz(
		WithMusicBrainzFetcher(fetcher),
		WithMusicBrainzInterval(time.Second),
		WithMusicBrainzSingleAttempt(),
		WithMusicBrainzClock(func() time.Time { return now }),
	)
	resolver := Resolver{MusicBrainz: musicBrainz}
	lookup, _ := resolver.Begin(Request{Path: "/music/local.flac", Artist: "A", Title: "T"})

	step := lookup.Step() // Search request.
	if step.Wait > 0 || step.Done {
		t.Fatalf("search step = %+v", step)
	}
	if fetcher.count() != 1 {
		t.Fatalf("requests after search = %d, want 1", fetcher.count())
	}
	step = lookup.Step() // Must report the pace wait without a request.
	if step.Wait != time.Second {
		t.Fatalf("cover step Wait = %v, want 1s", step.Wait)
	}
	if fetcher.count() != 1 {
		t.Fatalf("requests during pace wait = %d, want 1", fetcher.count())
	}
	now = now.Add(step.Wait)
	step = lookup.Step()
	if !step.Done || step.Err != nil {
		t.Fatalf("cover result = %+v", step)
	}
	if fetcher.count() != 2 {
		t.Fatalf("requests after cover = %d, want 2", fetcher.count())
	}
	if !strings.HasSuffix(step.Info.Image, "/release-group/00000000-0000-0000-0000-000000000006/front-500") {
		t.Fatalf("Image = %q", step.Info.Image)
	}
}

func TestLookupJoinsFailuresAndKeepsPartialAnswer(t *testing.T) {
	fetcher := &scriptedFetcher{respond: func(request FetchRequest) (FetchResponse, error) {
		switch {
		case strings.Contains(request.URL, "ws.audioscrobbler.com"):
			return FetchResponse{Status: 403}, nil
		case request.Method == "HEAD":
			return FetchResponse{Status: 200}, nil
		default:
			return FetchResponse{Status: 200, Body: []byte(`{"recordings":[{"id":"00000000-0000-0000-0000-000000000003","score":100,"title":"T","artist-credit":[{"artist":{"id":"00000000-0000-0000-0000-000000000004"}}],"releases":[{"release-group":{"id":"00000000-0000-0000-0000-000000000006","primary-type":"Album"}}]}]}`)}, nil
		}
	}}
	source := &fakeProviderSource{resolve: func(context.Context, Request, provider.Target) (ProviderResult, error) {
		return ProviderResult{}, errors.New("provider artwork returned HTTP 503")
	}}
	resolver := Resolver{
		LastFM:          NewLastFM("key", WithLastFMFetcher(fetcher)),
		ProviderSources: []ProviderSource{source},
		MusicBrainz:     NewMusicBrainz(WithMusicBrainzFetcher(fetcher), WithMusicBrainzInterval(0), WithMusicBrainzSingleAttempt()),
	}
	lookup, _ := resolver.Begin(Request{Path: "/music/song.flac", Artist: "A", Title: "T"})
	reports, err, _ := runIncremental(t, lookup, nil)
	if err == nil {
		t.Fatal("lookup reported no error")
	}
	if !strings.Contains(err.Error(), "Last.fm") || !strings.Contains(err.Error(), "provider artwork returned HTTP 503") {
		t.Fatalf("error = %v, want both failures joined", err)
	}
	if len(reports) != 1 {
		t.Fatalf("reports = %d, want 1", len(reports))
	}
	if reports[0].Image == "" {
		t.Fatalf("partial answer lost its MusicBrainz cover: %+v", reports[0])
	}
}

func TestLookupDoesNotRetryMusicBrainzInOneAttemptMode(t *testing.T) {
	fetcher := &scriptedFetcher{respond: func(FetchRequest) (FetchResponse, error) {
		return FetchResponse{Status: 503}, nil
	}}
	resolver := Resolver{MusicBrainz: NewMusicBrainz(
		WithMusicBrainzFetcher(fetcher),
		WithMusicBrainzInterval(0),
		WithMusicBrainzSingleAttempt(),
	)}
	lookup, _ := resolver.Begin(Request{Path: "/music/local.flac", Artist: "A", Title: "T"})
	_, err, _ := runIncremental(t, lookup, nil)
	if err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("error = %v, want provider 503", err)
	}
	if fetcher.count() != 1 {
		t.Fatalf("requests = %d, want 1 in single-attempt mode", fetcher.count())
	}
}

func TestLookupCoversPlayerSnapshotCover(t *testing.T) {
	const cover = "https://i.scdn.co/image/x"
	fetcher := &scriptedFetcher{respond: func(FetchRequest) (FetchResponse, error) {
		return FetchResponse{Status: 200, Body: []byte(`{"track":{"url":"https://www.last.fm/music/A/_/T","artist":{"url":"https://www.last.fm/music/A"}}}`)}, nil
	}}
	mbFetcher := &scriptedFetcher{respond: func(FetchRequest) (FetchResponse, error) {
		return FetchResponse{Status: 200, Body: []byte(`{"recordings":[]}`)}, nil
	}}
	resolver := Resolver{
		LastFM:      NewLastFM("key", WithLastFMFetcher(fetcher)),
		MusicBrainz: NewMusicBrainz(WithMusicBrainzFetcher(mbFetcher), WithMusicBrainzInterval(0), WithMusicBrainzSingleAttempt()),
	}
	lookup, _ := resolver.Begin(Request{Path: "spotify:track:abc", Artist: "A", Title: "T", AlbumArtURL: cover})
	reports, err, _ := runIncremental(t, lookup, nil)
	if err != nil {
		t.Fatalf("error = %v", err)
	}
	if len(reports) != 1 || reports[0].Image != cover || reports[0].TrackURL != "https://www.last.fm/music/A/_/T" {
		t.Fatalf("reports = %+v", reports)
	}
	if mbFetcher.count() != 0 {
		t.Fatalf("MusicBrainz requests = %d, want 0 when the snapshot supplied the cover", mbFetcher.count())
	}
}

func TestLookupReturnsErrorsFromTransportWithoutSleeping(t *testing.T) {
	fetcher := &scriptedFetcher{respond: func(FetchRequest) (FetchResponse, error) {
		return FetchResponse{}, errors.New("offline")
	}}
	resolver := Resolver{LastFM: NewLastFM("key", WithLastFMFetcher(fetcher))}
	lookup, _ := resolver.Begin(Request{Path: "/music/local.flac", Artist: "A", Title: "T"})
	reports, err, _ := runIncremental(t, lookup, nil)
	if err == nil || !strings.Contains(err.Error(), "Last.fm request failed") {
		t.Fatalf("error = %v, want Last.fm failure", err)
	}
	if len(reports) != 1 {
		t.Fatalf("reports = %d, want one final report", len(reports))
	}
}
