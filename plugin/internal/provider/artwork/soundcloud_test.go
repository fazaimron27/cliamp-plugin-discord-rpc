package providerartwork

// This file tests the SoundCloud source from inside the package, where the
// request count and the lookup map are visible. What it holds is that only a
// SoundCloud track asks, that the thumbnail is held to the same publishable-URL
// rule as every other image, and that a 404 and a 5xx are different answers.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/artwork"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/provider"
)

// soundCloudServer serves the oEmbed answer a test chooses and records the
// requests it received.
type soundCloudServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests int
	queries  []url.Values
	agents   []string
}

// newSoundCloudServer starts a server answering with status and body, and
// returns it with a resolver pointed at it.
func newSoundCloudServer(t *testing.T, status int, body string, options ...SoundCloudOption) (*soundCloudServer, *SoundCloud) {
	t.Helper()
	server := &soundCloudServer{}
	server.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		server.mu.Lock()
		server.requests++
		server.queries = append(server.queries, r.URL.Query())
		server.agents = append(server.agents, r.Header.Get("User-Agent"))
		server.mu.Unlock()
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	options = append([]SoundCloudOption{
		WithSoundCloudEndpoint(server.URL + "/oembed"),
		WithSoundCloudFetcher(fetcherFor(server.Client())),
	}, options...)
	return server, NewSoundCloud(options...)
}

// count returns the requests served so far.
func (s *soundCloudServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests
}

// TestSoundCloudReturnsTheTrackThumbnail is the happy path: the document names
// the image, and the request asks about the canonical page for the track.
func TestSoundCloudReturnsTheTrackThumbnail(t *testing.T) {
	server, resolver := newSoundCloudServer(t, http.StatusOK,
		`{"thumbnail_url":"https://i2.sndcdn.com/artworks-abc-t500x500.jpg"}`)

	image, err := resolver.Artwork(context.Background(), "https://m.soundcloud.com/artist/song?in=other/sets")
	if err != nil {
		t.Fatalf("Artwork() error = %v", err)
	}
	want := "https://i2.sndcdn.com/artworks-abc-t500x500.jpg"
	if image != want {
		t.Errorf("Artwork() = %q; want %q", image, want)
	}
	if got := server.count(); got != 1 {
		t.Fatalf("requests = %d; want 1", got)
	}
	query := server.queries[0]
	if got := query.Get("format"); got != "json" {
		t.Errorf("format = %q; want json", got)
	}
	if got := query.Get("url"); got != "https://soundcloud.com/artist/song" {
		t.Errorf("url = %q; want the canonical track page", got)
	}
	if agent := server.agents[0]; !strings.HasPrefix(agent, "cliamp-discord-rpc/") {
		t.Errorf("User-Agent = %q; want the plugin identifier", agent)
	}
}

// TestSoundCloudAsksNothingForPathsItCannotAnswer is the guard that keeps the
// source free on every other provider: a path that is not a SoundCloud track
// is refused before a request is built.
func TestSoundCloudAsksNothingForPathsItCannotAnswer(t *testing.T) {
	server, resolver := newSoundCloudServer(t, http.StatusOK,
		`{"thumbnail_url":"https://i1.sndcdn.com/artworks-abc-t500x500.jpg"}`)

	paths := []string{
		"spotify:track:4uLU6hMCjMI75M1A2tKUQC",
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://soundcloud.com/artist/tracks",
		"https://soundcloud.com/artist/sets/summer",
		"https://soundcloud.com/artist",
		"https://www.mixcloud.com/artist/show",
		"/music/song.flac",
		"",
	}
	for _, path := range paths {
		image, err := resolver.Artwork(context.Background(), path)
		if err != nil {
			t.Errorf("Artwork(%q) error = %v; want none", path, err)
		}
		if image != "" {
			t.Errorf("Artwork(%q) = %q; want an empty answer", path, image)
		}
	}
	if got := server.count(); got != 0 {
		t.Errorf("requests = %d; want 0 for paths that are not SoundCloud tracks", got)
	}
}

// TestSoundCloudRefusesAnUnpublishableThumbnail holds the document to the same
// host rule as every other image: a provider answer is not a reason to publish
// a destination the card cannot verify.
func TestSoundCloudRefusesAnUnpublishableThumbnail(t *testing.T) {
	thumbnails := []string{
		"https://evil.example/artworks-abc-t500x500.jpg",
		"https://sndcdn.com.evil.example/artworks-abc-t500x500.jpg",
		"https://sndcdn.com/artworks-abc-t500x500.jpg",
		"http://i1.sndcdn.com/artworks-abc-t500x500.jpg",
		"https://i1.sndcdn.com.evil.example/artworks-abc-t500x500.jpg",
		"",
	}
	for _, thumbnail := range thumbnails {
		t.Run(thumbnail, func(t *testing.T) {
			_, resolver := newSoundCloudServer(t, http.StatusOK,
				`{"thumbnail_url":"`+thumbnail+`"}`)
			image, err := resolver.Artwork(context.Background(), "https://soundcloud.com/artist/song")
			if err != nil {
				t.Fatalf("Artwork() error = %v; want none", err)
			}
			if image != "" {
				t.Errorf("Artwork() = %q; want it refused", image)
			}
		})
	}
}

// TestSoundCloudTreatsANotFoundTrackAsNoArtwork keeps a private or removed
// track from becoming a reported failure: the provider answered about the
// track, and the answer is that there is no image.
func TestSoundCloudTreatsANotFoundTrackAsNoArtwork(t *testing.T) {
	_, resolver := newSoundCloudServer(t, http.StatusNotFound, "")
	image, err := resolver.Artwork(context.Background(), "https://soundcloud.com/artist/song")
	if err != nil {
		t.Fatalf("Artwork() error = %v; want none for a 404", err)
	}
	if image != "" {
		t.Errorf("Artwork() = %q; want an empty answer", image)
	}
}

// TestSoundCloudTreatsAMissingThumbnailAsNoArtwork covers a track the document
// knows but has no art for, which is not a failure either.
func TestSoundCloudTreatsAMissingThumbnailAsNoArtwork(t *testing.T) {
	_, resolver := newSoundCloudServer(t, http.StatusOK, `{"title":"Royalty"}`)
	image, err := resolver.Artwork(context.Background(), "https://soundcloud.com/artist/song")
	if err != nil {
		t.Fatalf("Artwork() error = %v; want none", err)
	}
	if image != "" {
		t.Errorf("Artwork() = %q; want an empty answer", image)
	}
}

// TestSoundCloudReportsAProviderFailure names the service so the resolver's log
// line says which source answered badly instead of looking like a track with
// no art.
func TestSoundCloudReportsAProviderFailure(t *testing.T) {
	_, resolver := newSoundCloudServer(t, http.StatusServiceUnavailable, "")
	image, err := resolver.Artwork(context.Background(), "https://soundcloud.com/artist/song")
	if err == nil || !strings.Contains(err.Error(), "SoundCloud returned HTTP 503") {
		t.Fatalf("Artwork() error = %v; want the provider named", err)
	}
	if image != "" {
		t.Errorf("Artwork() = %q; want an empty answer", image)
	}
}

// TestSoundCloudRemembersAHitAndItsExpiry is the cache guard: a track that
// plays twice costs one request, and the entry is dropped once the TTL passes
// so the map does not grow for the process lifetime.
func TestSoundCloudRemembersAHitAndItsExpiry(t *testing.T) {
	now := time.Unix(1000, 0)
	server, resolver := newSoundCloudServer(t, http.StatusOK,
		`{"thumbnail_url":"https://i1.sndcdn.com/artworks-abc-t500x500.jpg"}`,
		WithSoundCloudClock(func() time.Time { return now }))

	for i := 0; i < 2; i++ {
		if _, err := resolver.Artwork(context.Background(), "https://soundcloud.com/artist/song"); err != nil {
			t.Fatal(err)
		}
	}
	if got := server.count(); got != 1 {
		t.Fatalf("requests = %d; want 1 while the answer is cached", got)
	}

	now = now.Add(artwork.CacheTTL + time.Second)
	if _, err := resolver.Artwork(context.Background(), "https://soundcloud.com/artist/song"); err != nil {
		t.Fatal(err)
	}
	if got := server.count(); got != 2 {
		t.Errorf("requests = %d; want the expired answer refetched", got)
	}
}

// TestSoundCloudRetriesAMissAfterTheRetryWindow pins the other half of the
// cache: an answer without an image is remembered for the short window, not an
// hour, so a transient miss is asked about again.
func TestSoundCloudRetriesAMissAfterTheRetryWindow(t *testing.T) {
	now := time.Unix(1000, 0)
	server, resolver := newSoundCloudServer(t, http.StatusNotFound, "",
		WithSoundCloudClock(func() time.Time { return now }))

	for i := 0; i < 2; i++ {
		if _, err := resolver.Artwork(context.Background(), "https://soundcloud.com/artist/song"); err != nil {
			t.Fatal(err)
		}
	}
	if got := server.count(); got != 1 {
		t.Fatalf("requests = %d; want the miss remembered", got)
	}

	now = now.Add(artwork.FailureRetry + time.Second)
	if _, err := resolver.Artwork(context.Background(), "https://soundcloud.com/artist/song"); err != nil {
		t.Fatal(err)
	}
	if got := server.count(); got != 2 {
		t.Errorf("requests = %d; want the miss retried after artwork.FailureRetry", got)
	}
}

// TestSoundCloudForgetsExpiredLookups asserts on what the resolver retains.
// Without pruning, a track looked up once would hold an entry until the process
// exited.
func TestSoundCloudForgetsExpiredLookups(t *testing.T) {
	now := time.Unix(1000, 0)
	_, resolver := newSoundCloudServer(t, http.StatusOK,
		`{"thumbnail_url":"https://i1.sndcdn.com/artworks-abc-t500x500.jpg"}`,
		WithSoundCloudClock(func() time.Time { return now }))
	if _, err := resolver.Artwork(context.Background(), "https://soundcloud.com/artist/first"); err != nil {
		t.Fatal(err)
	}

	now = now.Add(artwork.CacheTTL + time.Second)
	if _, err := resolver.Artwork(context.Background(), "https://soundcloud.com/artist/second"); err != nil {
		t.Fatal(err)
	}
	if got := len(resolver.known); got != 1 {
		t.Errorf("remembered lookups = %d; want the expired entry dropped", got)
	}
}

// TestSoundCloudResolveUsesTheValidatedTarget exercises the generic
// ProviderSource contract the engine composes: an already validated target is
// sent to oEmbed once and returned as the provider's artwork contribution.
func TestSoundCloudResolveUsesTheValidatedTarget(t *testing.T) {
	const cover = "https://i1.sndcdn.com/artworks-contract-t500x500.jpg"
	server, resolver := newSoundCloudServer(t, http.StatusOK,
		`{"thumbnail_url":"`+cover+`"}`)
	target := provider.Resolve("https://m.soundcloud.com/artist/song?in=other/sets")
	if !resolver.Handles(target) {
		t.Fatal("Handles() = false for a validated SoundCloud track")
	}
	result, err := resolver.Resolve(context.Background(), artwork.Request{}, target)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if result.Image != cover {
		t.Errorf("Resolve().Image = %q; want %q", result.Image, cover)
	}
	if got := server.count(); got != 1 {
		t.Fatalf("requests = %d; want 1", got)
	}
	if got := server.queries[0].Get("url"); got != "https://soundcloud.com/artist/song" {
		t.Errorf("url = %q; want the canonical track page", got)
	}
}
