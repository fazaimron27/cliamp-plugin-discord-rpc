package artwork

// This file tests the resolver's retention from inside the package, where the
// lookup map is visible: an entry that has expired must be dropped when the
// next lookup is written.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// TestLastFMForgetsExpiredLookupsInsteadOfGrowingForever asserts on what the
// resolver retains, which is why it is written inside the package rather than
// in the external test package beside it: unbounded growth is a property of the
// memory held, and nothing in the public API reports that. Before this was
// guarded, both lookup maps were written for the daemon's lifetime and never
// pruned, so a track that failed once held an entry until the process exited.
//
// The clock moves a day on, past any expiry the resolver applies, so the first
// track can no longer be worth holding; the second lookup is what has to notice
// and drop it.
func TestLastFMForgetsExpiredLookupsInsteadOfGrowingForever(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"track":{"album":{"image":[{"#text":"https://img/large.jpg"}]}}}`))
	}))
	defer server.Close()

	now := time.Unix(1000, 0)
	resolver := NewLastFM("key",
		WithEndpoint(server.URL),
		WithFetcher(fetcherFor(server.Client())),
		WithClock(func() time.Time { return now }),
	)

	if _, err := resolver.Resolve(context.Background(), "First", "Track"); err != nil {
		t.Fatal(err)
	}
	if held := len(resolver.known); held != 1 {
		t.Fatalf("lookups held = %d, want 1", held)
	}

	now = now.Add(24 * time.Hour)
	if _, err := resolver.Resolve(context.Background(), "Second", "Track"); err != nil {
		t.Fatal(err)
	}
	if held := len(resolver.known); held != 1 {
		t.Fatalf("lookups held = %d, want 1: an expired entry was never dropped", held)
	}
}

// The daemon starts a Last.fm lookup on a goroutine and a track change can
// start another before the first answers, so two Resolve calls can overlap and
// share the lookup map. Run with -race, this is the guard that the map is safe
// under that overlap; without it, it still proves both calls get their answer.
func TestLastFMServesOverlappingLookups(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(time.Millisecond)
		_, _ = w.Write([]byte(`{"track":{"url":"https://www.last.fm/music/Cher/_/Believe",` +
			`"artist":{"url":"https://www.last.fm/music/Cher"},` +
			`"album":{"image":[{"#text":"https://img/large.jpg"}]}}}`))
	}))
	defer server.Close()
	resolver := NewLastFM("key", WithEndpoint(server.URL), WithFetcher(fetcherFor(server.Client())))

	const (
		lookups    = 16
		iterations = 10
	)
	var wait sync.WaitGroup
	wait.Add(lookups)
	for index := 0; index < lookups; index++ {
		go func(index int) {
			defer wait.Done()
			for attempt := 0; attempt < iterations; attempt++ {
				artist := fmt.Sprintf("Artist %d/%d", index, attempt)
				info, err := resolver.Resolve(context.Background(), artist, "Believe")
				if err != nil {
					t.Errorf("Resolve() error = %v", err)
				}
				if info.TrackURL != "https://www.last.fm/music/Cher/_/Believe" {
					t.Errorf("TrackURL = %q; want the resolved page", info.TrackURL)
				}
			}
		}(index)
	}
	wait.Wait()
}
