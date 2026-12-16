package artwork

// This file tests the MusicBrainz and Cover Art Archive resolver from inside
// the package, where its pacing, retry, and caches are visible: none of them
// is part of the public answer, and all of them are what keeps a keyless
// catalog from being asked more often than its provider allows.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The identifiers below are canonical UUIDs, which is the only shape the
// resolver will place in a URL it constructs. They are distinct so a test can
// tell one page from another by looking at the path.
const (
	weakRecording    = "00000000-0000-0000-0000-000000000001"
	karaokeRecording = "00000000-0000-0000-0000-000000000002"
	bestRecording    = "00000000-0000-0000-0000-000000000003"
	bestArtist       = "00000000-0000-0000-0000-000000000004"
	singleGroup      = "00000000-0000-0000-0000-000000000005"
	albumGroup       = "00000000-0000-0000-0000-000000000006"
)

// musicBrainzRecording is one entry of a search response, rendered as the
// provider sends it. The score, title, credits and release groups are the
// fields the ranking reads.
func recordingJSON(id string, score int, title string, artist string, groups ...string) string {
	releases := make([]string, 0, len(groups))
	for _, group := range groups {
		primary := "Album"
		if group == singleGroup {
			primary = "Single"
		}
		releases = append(releases, `{"release-group":{"id":"`+group+`","primary-type":"`+primary+`"}}`)
	}
	return `{"id":"` + id + `","score":` + strconv.Itoa(score) + `,"title":"` + title +
		`","artist-credit":[{"artist":{"id":"` + artist + `"}}],"releases":[` +
		strings.Join(releases, ",") + `]}`
}

// searchServer serves one recording search response and records how it was
// asked.
type searchServer struct {
	server  *httptest.Server
	mu      sync.Mutex
	count   int
	query   url.Values
	agent   string
	respond func(w http.ResponseWriter, attempt int)
}

func newSearchServer(t *testing.T, respond func(w http.ResponseWriter, attempt int)) *searchServer {
	t.Helper()
	recorder := &searchServer{respond: respond}
	recorder.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder.mu.Lock()
		recorder.count++
		attempt := recorder.count
		recorder.query = r.URL.Query()
		recorder.agent = r.Header.Get("User-Agent")
		recorder.mu.Unlock()
		recorder.respond(w, attempt)
	}))
	t.Cleanup(recorder.server.Close)
	return recorder
}

func (s *searchServer) resolver(options ...MusicBrainzOption) *MusicBrainz {
	options = append([]MusicBrainzOption{
		WithMusicBrainzEndpoint(s.server.URL + "/"),
		WithCoverArtEndpoint(s.server.URL + "/"),
		WithMusicBrainzFetcher(fetcherFor(s.server.Client())),
		WithMusicBrainzInterval(0),
	}, options...)
	return NewMusicBrainz(options...)
}

func (s *searchServer) requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.count
}

// A search returns the recording the provider ranked best: the highest score,
// then an exact title, then the release group a cover can hang from. An album
// outranks a single because an album-level image is the one a listener
// recognizes for the track.
func TestMusicBrainzSearchReturnsTheBestRecording(t *testing.T) {
	body := `{"recordings":[` + strings.Join([]string{
		recordingJSON(weakRecording, 40, "Believe", bestArtist, albumGroup),
		recordingJSON(karaokeRecording, 100, "Believe (Karaoke)", bestArtist),
		recordingJSON(bestRecording, 100, "Believe", bestArtist, singleGroup, albumGroup),
	}, ",") + `]}`
	server := newSearchServer(t, func(w http.ResponseWriter, _ int) {
		_, _ = w.Write([]byte(body))
	})

	match, err := server.resolver().Search(context.Background(), "Cher", "Believe")
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if match.TrackURL != "https://musicbrainz.org/recording/"+bestRecording {
		t.Errorf("TrackURL = %q; want the exact recording", match.TrackURL)
	}
	if match.ArtistURL != "https://musicbrainz.org/artist/"+bestArtist {
		t.Errorf("ArtistURL = %q; want the credited artist", match.ArtistURL)
	}
	if match.ReleaseGroup != albumGroup {
		t.Errorf("ReleaseGroup = %q; want the album over the single", match.ReleaseGroup)
	}

	server.mu.Lock()
	defer server.mu.Unlock()
	if got := server.query.Get("query"); got != `artist:"Cher" AND recording:"Believe"` {
		t.Errorf("query = %q", got)
	}
	if got := server.query.Get("fmt"); got != "json" {
		t.Errorf("fmt = %q; want json", got)
	}
	if got := server.query.Get("limit"); got != "5" {
		t.Errorf("limit = %q; want 5", got)
	}
	if !strings.Contains(server.agent, "cliamp-discord-rpc/") ||
		!strings.Contains(server.agent, "github.com/fazaimron27/cliamp-plugin-discord-rpc") {
		t.Errorf("User-Agent = %q; want the binary and a contact URL", server.agent)
	}
}

// A result the provider itself scored below the floor is refused rather than
// published as a confident wrong match.
func TestMusicBrainzSearchRefusesAWeakMatch(t *testing.T) {
	server := newSearchServer(t, func(w http.ResponseWriter, _ int) {
		_, _ = w.Write([]byte(`{"recordings":[` +
			recordingJSON(bestRecording, 59, "Believe", bestArtist, albumGroup) + `]}`))
	})

	match, err := server.resolver().Search(context.Background(), "Cher", "Believe")
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if match != (Match{}) {
		t.Errorf("Search() = %+v; want no match below the score floor", match)
	}
}

// A recording the response did not give a usable identifier cannot be linked,
// so it is skipped even when its score is the highest.
func TestMusicBrainzSearchSkipsAnInvalidIdentifier(t *testing.T) {
	server := newSearchServer(t, func(w http.ResponseWriter, _ int) {
		_, _ = w.Write([]byte(`{"recordings":[` +
			recordingJSON("not-a-uuid", 100, "Believe", bestArtist, albumGroup) +
			`,` + recordingJSON(bestRecording, 90, "Believe", bestArtist, albumGroup) + `]}`))
	})

	match, err := server.resolver().Search(context.Background(), "Cher", "Believe")
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if match.TrackURL != "https://musicbrainz.org/recording/"+bestRecording {
		t.Errorf("TrackURL = %q; want the valid result", match.TrackURL)
	}
}

// An artist or title of only whitespace is not searched: MusicBrainz indexes
// recordings by both, and a request without them would spend the rate limit on
// a guess.
func TestMusicBrainzSearchSkipsAnEmptyQuery(t *testing.T) {
	server := newSearchServer(t, func(http.ResponseWriter, int) {})

	resolver := server.resolver()
	for _, pair := range [][2]string{{"", "Track"}, {"Artist", "   "}, {"  ", "\t"}} {
		match, err := resolver.Search(context.Background(), pair[0], pair[1])
		if err != nil {
			t.Fatalf("Search(%q, %q) error = %v", pair[0], pair[1], err)
		}
		if match != (Match{}) {
			t.Errorf("Search(%q, %q) = %+v; want an empty answer", pair[0], pair[1], match)
		}
	}
	if got := server.requests(); got != 0 {
		t.Errorf("requests = %d; want no request without an artist and title", got)
	}
}

// The query language's metacharacters are escaped, so an artist or title is
// searched for literally rather than interpreted as syntax.
func TestEscapeLuceneQuotesMetacharacters(t *testing.T) {
	const input = `AC/DC: "Live" (1990) [Remaster] + bonus - x & y | z ! ? ~ * {a} ^b`
	const want = `AC\/DC\: \"Live\" \(1990\) \[Remaster\] \+ bonus \- x \& y \| z \! \? \~ \* \{a\} \^b`
	if got := escapeLucene(input); got != want {
		t.Errorf("escapeLucene(%q) = %q; want %q", input, got, want)
	}
}

// A found answer is held for the cache TTL, long enough that the daemon does
// not ask again for a track it is still playing. A miss is held for the
// shorter failure interval, so a catalog that gains the recording is retried
// without a request on every track change.
func TestMusicBrainzRemembersSearchesAndMisses(t *testing.T) {
	matchBody := `{"recordings":[` +
		recordingJSON(bestRecording, 100, "Believe", bestArtist, albumGroup) + `]}`

	now := time.Unix(1000, 0)
	server := newSearchServer(t, func(w http.ResponseWriter, attempt int) {
		if attempt == 1 {
			_, _ = w.Write([]byte(matchBody))
			return
		}
		_, _ = w.Write([]byte(`{"recordings":[]}`))
	})
	resolver := server.resolver(WithMusicBrainzClock(func() time.Time { return now }))

	first, err := resolver.Search(context.Background(), "Cher", "Believe")
	if err != nil || first.TrackURL == "" {
		t.Fatalf("first Search() = %+v, %v", first, err)
	}
	if _, err := resolver.Search(context.Background(), "Cher", "Believe"); err != nil {
		t.Fatal(err)
	}
	if got := server.requests(); got != 1 {
		t.Errorf("requests = %d; want the remembered answer served without a request", got)
	}

	now = now.Add(cacheTTL + time.Second)
	miss, err := resolver.Search(context.Background(), "Nobody", "Nothing")
	if err != nil {
		t.Fatal(err)
	}
	if miss != (Match{}) {
		t.Errorf("miss = %+v; want an empty answer", miss)
	}
	if _, err := resolver.Search(context.Background(), "Nobody", "Nothing"); err != nil {
		t.Fatal(err)
	}
	if got := server.requests(); got != 2 {
		t.Errorf("requests = %d; want the expired answer refetched and the miss remembered", got)
	}

	now = now.Add(failureRetry + time.Second)
	if _, err := resolver.Search(context.Background(), "Nobody", "Nothing"); err != nil {
		t.Fatal(err)
	}
	if got := server.requests(); got != 3 {
		t.Errorf("requests = %d; want the miss retried after failureRetry", got)
	}
}

// A 503 is the provider's busy answer, and it is retried once after the
// interval. Two busy answers are reported rather than hidden, with the service
// named so the daemon's log line says which catalog failed.
func TestMusicBrainzRetriesA503Once(t *testing.T) {
	busy := newSearchServer(t, func(w http.ResponseWriter, _ int) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	_, err := busy.resolver().Search(context.Background(), "Cher", "Believe")
	if err == nil || !strings.Contains(err.Error(), "MusicBrainz returned HTTP 503") {
		t.Fatalf("Search() error = %v; want the provider named", err)
	}
	if got := busy.requests(); got != 2 {
		t.Errorf("requests = %d; want one retry", got)
	}

	body := `{"recordings":[` +
		recordingJSON(bestRecording, 100, "Believe", bestArtist, albumGroup) + `]}`
	recovering := newSearchServer(t, func(w http.ResponseWriter, attempt int) {
		if attempt == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(body))
	})
	match, err := recovering.resolver().Search(context.Background(), "Cher", "Believe")
	if err != nil {
		t.Fatalf("Search() error = %v; want the retry to succeed", err)
	}
	if match.TrackURL == "" {
		t.Error("Search() = no match; want the answer from the retry")
	}
	if got := recovering.requests(); got != 2 {
		t.Errorf("requests = %d; want exactly one retry", got)
	}
}

// sendTimes records when the client hands a request to the transport, which is
// the point pacing controls. Server arrival times are not usable for this: the
// first request pays connection setup the second does not, so arrival order can
// narrow the measured gap even when the sends are paced exactly.
type sendTimes struct {
	mu    sync.Mutex
	times []time.Time
}

func (s *sendTimes) record() {
	s.mu.Lock()
	s.times = append(s.times, time.Now())
	s.mu.Unlock()
}

func (s *sendTimes) snapshot() []time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Time(nil), s.times...)
}

// roundTripper records each send and delegates to the test server's transport.
type roundTripper struct {
	inner http.RoundTripper
	sends *sendTimes
}

func (r roundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	r.sends.record()
	return r.inner.RoundTrip(req)
}

// Requests are paced, not merely issued: MusicBrainz allows one per second per
// IP, and two tracks can overlap in the daemon. The sends are measured at the
// transport, where pacing acts; the tolerance covers the small scheduling
// difference between the two calls, which load can widen by a few milliseconds
// but never by the whole interval.
func TestMusicBrainzPacesTwoRequests(t *testing.T) {
	const interval = 40 * time.Millisecond
	const tolerance = 5 * time.Millisecond
	sends := &sendTimes{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"recordings":[]}`))
	}))
	t.Cleanup(server.Close)

	client := server.Client()
	client.Transport = roundTripper{inner: client.Transport, sends: sends}
	resolver := NewMusicBrainz(
		WithMusicBrainzEndpoint(server.URL+"/"),
		WithMusicBrainzFetcher(fetcherFor(client)),
		WithMusicBrainzInterval(interval),
	)
	for _, title := range []string{"One", "Two"} {
		if _, err := resolver.Search(context.Background(), "Artist", title); err != nil {
			t.Fatal(err)
		}
	}
	times := sends.snapshot()
	if len(times) != 2 {
		t.Fatalf("requests = %d; want 2", len(times))
	}
	if gap := times[1].Sub(times[0]); gap < interval-tolerance {
		t.Errorf("gap = %v; want at least %v between sends", gap, interval-tolerance)
	}
}

// A front image is linked, never downloaded: the archive's redirect proves it
// exists, and the URL published is the stable front-500 one rather than the
// archive.org location the redirect names.
func TestMusicBrainzCoverLinksTheFrontImage(t *testing.T) {
	var method, path, agent string
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/image" {
			w.WriteHeader(http.StatusOK)
			return
		}
		method, path, agent = r.Method, r.URL.Path, r.Header.Get("User-Agent")
		w.Header().Set("Location", server.URL+"/image")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	t.Cleanup(server.Close)

	resolver := NewMusicBrainz(
		WithCoverArtEndpoint(server.URL+"/"),
		WithMusicBrainzFetcher(fetcherFor(server.Client())),
		WithMusicBrainzInterval(0),
	)
	image, err := resolver.Cover(context.Background(), albumGroup)
	if err != nil {
		t.Fatalf("Cover() error = %v", err)
	}
	want := server.URL + "/release-group/" + albumGroup + "/front-500"
	if image != want {
		t.Errorf("Cover() = %q; want %q", image, want)
	}
	if method != http.MethodHead {
		t.Errorf("method = %q; want HEAD", method)
	}
	if path != "/release-group/"+albumGroup+"/front-500" {
		t.Errorf("path = %q; want the front-500 path", path)
	}
	if !strings.Contains(agent, "cliamp-discord-rpc/") {
		t.Errorf("User-Agent = %q; want the descriptive client", agent)
	}
}

// The archive answers 404 when it has no front image, which is an answer rather
// than a failure. Any other non-success status is a failure, because the daemon
// does not know whether the image exists.
func TestMusicBrainzCoverSeparatesAMissingImageFromAFailure(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		wantImage bool
		wantErr   bool
	}{
		{"no front image", http.StatusNotFound, false, false},
		{"a front image", http.StatusOK, true, false},
		{"the archive is broken", http.StatusInternalServerError, false, true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(testCase.status)
			}))
			t.Cleanup(server.Close)

			resolver := NewMusicBrainz(
				WithCoverArtEndpoint(server.URL+"/"),
				WithMusicBrainzFetcher(fetcherFor(server.Client())),
				WithMusicBrainzInterval(0),
			)
			image, err := resolver.Cover(context.Background(), albumGroup)
			if (err != nil) != testCase.wantErr {
				t.Fatalf("Cover() error = %v; want error %t", err, testCase.wantErr)
			}
			want := ""
			if testCase.wantImage {
				want = server.URL + "/release-group/" + albumGroup + "/front-500"
			}
			if image != want {
				t.Errorf("Cover() = %q; want %q", image, want)
			}
		})
	}
}

// A release group that is not a canonical UUID names no path this package is
// willing to construct, so it asks nothing.
func TestMusicBrainzCoverSkipsAnInvalidReleaseGroup(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
	}))
	t.Cleanup(server.Close)

	resolver := NewMusicBrainz(
		WithCoverArtEndpoint(server.URL+"/"),
		WithMusicBrainzFetcher(fetcherFor(server.Client())),
		WithMusicBrainzInterval(0),
	)
	for _, group := range []string{"", "../../etc/passwd", "not-a-uuid"} {
		image, err := resolver.Cover(context.Background(), group)
		if err != nil || image != "" {
			t.Errorf("Cover(%q) = %q, %v; want no answer and no error", group, image, err)
		}
	}
	if requests != 0 {
		t.Errorf("requests = %d; want 0 for an invalid release group", requests)
	}
}

// Cover answers are remembered on the same split as searches: an image for the
// cache TTL, its absence for the shorter failure interval.
func TestMusicBrainzRemembersCoverAnswers(t *testing.T) {
	now := time.Unix(1000, 0)
	status := http.StatusOK
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(status)
	}))
	t.Cleanup(server.Close)

	resolver := NewMusicBrainz(
		WithCoverArtEndpoint(server.URL+"/"),
		WithMusicBrainzFetcher(fetcherFor(server.Client())),
		WithMusicBrainzInterval(0),
		WithMusicBrainzClock(func() time.Time { return now }),
	)

	if _, err := resolver.Cover(context.Background(), albumGroup); err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Cover(context.Background(), albumGroup); err != nil {
		t.Fatal(err)
	}
	if requests != 1 {
		t.Fatalf("requests = %d; want the remembered cover served without a request", requests)
	}

	status = http.StatusNotFound
	now = now.Add(cacheTTL + time.Second)
	if _, err := resolver.Cover(context.Background(), singleGroup); err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Cover(context.Background(), singleGroup); err != nil {
		t.Fatal(err)
	}
	if requests != 2 {
		t.Fatalf("requests = %d; want the missing cover remembered", requests)
	}

	now = now.Add(failureRetry + time.Second)
	if _, err := resolver.Cover(context.Background(), singleGroup); err != nil {
		t.Fatal(err)
	}
	if requests != 3 {
		t.Fatalf("requests = %d; want the missing cover retried after failureRetry", requests)
	}
}

// The caches drop expired entries rather than growing for the daemon's
// lifetime. This is written inside the package because unbounded growth is a
// property of the memory held, and nothing in the public API reports it.
func TestMusicBrainzForgetsExpiredLookups(t *testing.T) {
	now := time.Unix(1000, 0)
	server := newSearchServer(t, func(w http.ResponseWriter, _ int) {
		_, _ = w.Write([]byte(`{"recordings":[` +
			recordingJSON(bestRecording, 100, "Believe", bestArtist, albumGroup) + `]}`))
	})
	resolver := server.resolver(WithMusicBrainzClock(func() time.Time { return now }))

	if _, err := resolver.Search(context.Background(), "First", "Track"); err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Search(context.Background(), "First", "Track"); err != nil {
		t.Fatal(err)
	}
	if held := len(resolver.searches); held != 1 {
		t.Fatalf("searches held = %d; want 1", held)
	}

	now = now.Add(24 * time.Hour)
	if _, err := resolver.Search(context.Background(), "Second", "Track"); err != nil {
		t.Fatal(err)
	}
	if held := len(resolver.searches); held != 1 {
		t.Fatalf("searches held = %d; want the expired entry dropped", held)
	}

	if _, err := resolver.Cover(context.Background(), albumGroup); err != nil {
		t.Fatal(err)
	}
	if held := len(resolver.covers); held != 1 {
		t.Fatalf("covers held = %d; want 1", held)
	}
	now = now.Add(24 * time.Hour)
	if _, err := resolver.Cover(context.Background(), singleGroup); err != nil {
		t.Fatal(err)
	}
	if held := len(resolver.covers); held != 1 {
		t.Fatalf("covers held = %d; want the expired entry dropped", held)
	}
	if held := len(resolver.searches); held != 0 {
		t.Fatalf("searches held = %d; want the expired entry dropped", held)
	}
}

// A response that cannot be decoded is a failure, not a miss, so the daemon
// reports it instead of silently publishing nothing.
func TestMusicBrainzSearchReportsAMalformedResponse(t *testing.T) {
	server := newSearchServer(t, func(w http.ResponseWriter, _ int) {
		_, _ = w.Write([]byte(`{"recordings":`))
	})
	if _, err := server.resolver().Search(context.Background(), "Cher", "Believe"); err == nil {
		t.Fatal("Search() error = nil; want the decode failure")
	} else if !strings.Contains(err.Error(), "decode MusicBrainz response") {
		t.Errorf("Search() error = %v; want the decode context", err)
	}
}

// A request that cannot be built is reported as a failure. The URL is
// assembled from escaped values and a validated identifier, so this is the
// guard against a future caller passing something the parser refuses.
func TestMusicBrainzReportsABadRequest(t *testing.T) {
	server := newSearchServer(t, func(http.ResponseWriter, int) {})
	resolver := server.resolver(WithMusicBrainzEndpoint("://"))
	_, err := resolver.Search(context.Background(), "Cher", "Believe")
	if err == nil {
		t.Fatal("Search() error = nil; want the malformed endpoint reported")
	}
	if errors.Is(err, context.Canceled) {
		t.Errorf("Search() error = %v; want a request error", err)
	}
}

// The resolver can be asked about two tracks at once: the daemon starts a
// lookup on a goroutine and a track change can start another before the first
// has answered. The maps are shared state, so the caches must be safe under
// that overlap. Run with -race, this is the guard that they are; without it, it
// still proves the lookups return the right answers when they interleave.
func TestMusicBrainzServesOverlappingLookups(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusSeeOther)
			return
		}
		time.Sleep(time.Millisecond)
		_, _ = w.Write([]byte(`{"recordings":[` +
			recordingJSON(bestRecording, 100, "Believe", bestArtist, albumGroup) + `]}`))
	}))
	t.Cleanup(server.Close)
	resolver := NewMusicBrainz(
		WithMusicBrainzEndpoint(server.URL+"/"),
		WithCoverArtEndpoint(server.URL+"/"),
		WithMusicBrainzFetcher(fetcherFor(server.Client())),
		WithMusicBrainzInterval(0),
	)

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
				if _, err := resolver.Search(context.Background(), artist, "Believe"); err != nil {
					t.Errorf("Search() error = %v", err)
				}
				group := albumGroup
				if attempt%2 == 1 {
					group = singleGroup
				}
				if _, err := resolver.Cover(context.Background(), group); err != nil {
					t.Errorf("Cover() error = %v", err)
				}
			}
		}(index)
	}
	wait.Wait()
}
