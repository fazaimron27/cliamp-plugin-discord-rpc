package artwork

// This file is the MusicBrainz and Cover Art Archive half of artwork
// resolution: it is the residue catalog for tracks no provider page and no
// carried cover settles, and it supplies an exact artist page for a
// route-less provider. One recording search yields the public recording and
// artist pages and the release groups a cover may hang from; one Cover Art
// Archive request says whether the chosen release group has a front image.
//
// The two requests are deliberately separate. A search is worth making for the
// pages alone, and a cover is worth asking about only when the image is still
// empty after the carried cover has been consulted. Keeping them behind one
// type lets the lookup call the half it needs without a second lookup.
//
// Everything here is rate-limited and cached. MusicBrainz allows one request
// per second per IP and answers a burst with 503, and the plugin may have a
// lookup in flight for a track it has already left, so requests are serialized
// and paced rather than merely spaced. A failure is retried once; a result —
// including "no match" and "no art" — is remembered for the same TTLs the
// Last.fm cache uses.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// musicBrainzDefaultEndpoint is the web service root; recording/ is appended
	// by Search.
	musicBrainzDefaultEndpoint = "https://musicbrainz.org/ws/2/"
	// coverArtDefaultEndpoint is the Cover Art Archive root; a release group's
	// front image lives at release-group/<id>/front-500 beneath it.
	coverArtDefaultEndpoint = "https://coverartarchive.org/"

	// musicBrainzInterval is the provider's published ceiling: one request per
	// second per IP. It is a floor for the gap between two requests, not a
	// timeout.
	musicBrainzInterval = time.Second
	// musicBrainzResultLimit is how many recordings one search may return. The
	// ranking below only needs the top few, and a smaller page is a smaller
	// response from a service that asks clients to be gentle.
	musicBrainzResultLimit = 5
	// musicBrainzScoreFloor refuses a recording the search itself considers a
	// weak match. Scores are 0-100; an exact artist-and-title query lands at
	// 100, a variant at 80-90, and an unrelated recording below 60.
	musicBrainzScoreFloor = 60

	// musicBrainzPage names the constructed public pages, and coverArtPage the
	// image URL that is linked rather than fetched.
	musicBrainzPage       = "https://musicbrainz.org/recording/%s"
	musicBrainzArtistPage = "https://musicbrainz.org/artist/%s"
	coverArtFront         = "release-group/%s/front-500"

	// musicBrainzAgent is the descriptive client MusicBrainz asks for: the
	// binary and release, then a contact URL so an operator can attribute the
	// traffic.
	musicBrainzAgent = UserAgent +
		" (https://github.com/fazaimron27/cliamp-plugin-discord-rpc)"

	// musicBrainzEscape is the Lucene metacharacter set. A quote, colon or
	// parenthesis in an artist name would otherwise change the query rather
	// than being searched for.
	musicBrainzEscape = `+-\&|!(){}[]^"~*?:\/`
)

// Match is what one MusicBrainz search yields: the public pages for the
// recording and its artist, and the release group a cover lookup can use. An
// empty field is an answer the search did not supply, which is not an error.
type Match struct {
	TrackURL     string
	ArtistURL    string
	ReleaseGroup string
}

// MusicBrainz resolves the residue catalog for a track. It serializes its
// requests, paces them to the provider's one-per-second ceiling, and remembers
// each answer with an expiry.
type MusicBrainz struct {
	endpoint      string
	coverEndpoint string
	fetcher       Fetcher
	now           func() time.Time
	interval      time.Duration
	singleAttempt bool

	// requestMu is held across a whole request rather than around the pacing
	// arithmetic alone, because two lookups for two tracks can overlap and the
	// provider's limit is per IP, not per track.
	requestMu   sync.Mutex
	lastRequest time.Time

	// cacheMu guards the two maps. A track change can start a lookup while the
	// previous one is still in flight, so two Searches can overlap; the maps are
	// the only shared state they touch that requestMu does not already hold.
	cacheMu  sync.Mutex
	searches map[string]searchLookup
	covers   map[string]coverLookup
}

// searchLookup is a remembered search, and when it stops being worth serving.
type searchLookup struct {
	match   Match
	expires time.Time
}

// coverLookup is a remembered cover answer. A URL is held for CacheTTL; its
// absence for FailureRetry, like every other miss in this package.
type coverLookup struct {
	image   string
	expires time.Time
}

// MusicBrainzOption customizes a MusicBrainz resolver. The defaults are the
// public endpoints, a client with a four-second timeout, the real clock, and
// the provider's one-second interval.
type MusicBrainzOption func(*MusicBrainz)

// WithMusicBrainzEndpoint overrides the web service root.
func WithMusicBrainzEndpoint(endpoint string) MusicBrainzOption {
	return func(resolver *MusicBrainz) { resolver.endpoint = endpoint }
}

// WithCoverArtEndpoint overrides the Cover Art Archive root.
func WithCoverArtEndpoint(endpoint string) MusicBrainzOption {
	return func(resolver *MusicBrainz) { resolver.coverEndpoint = endpoint }
}

// WithMusicBrainzFetcher overrides the host HTTP fetcher used for both
// services.
func WithMusicBrainzFetcher(fetcher Fetcher) MusicBrainzOption {
	return func(resolver *MusicBrainz) { resolver.fetcher = fetcher }
}

// WithMusicBrainzClock overrides the clock that decides when a remembered
// answer expires.
func WithMusicBrainzClock(now func() time.Time) MusicBrainzOption {
	return func(resolver *MusicBrainz) { resolver.now = now }
}

// WithMusicBrainzInterval overrides the minimum gap between two requests. A
// zero interval disables pacing, which is what tests use; production keeps the
// provider's ceiling.
func WithMusicBrainzInterval(interval time.Duration) MusicBrainzOption {
	return func(resolver *MusicBrainz) { resolver.interval = interval }
}

// WithMusicBrainzSingleAttempt stops fetch from pacing or retrying internally.
// The incremental resolver uses it so one guest callback never sleeps or makes
// two network requests; the caller schedules the pace wait itself through
// PaceWait.
func WithMusicBrainzSingleAttempt() MusicBrainzOption {
	return func(resolver *MusicBrainz) { resolver.singleAttempt = true }
}

// NewMusicBrainz returns a resolver for the public services. It needs no key;
// the descriptive User-Agent is the whole of its identification.
func NewMusicBrainz(options ...MusicBrainzOption) *MusicBrainz {
	resolver := &MusicBrainz{
		endpoint:      musicBrainzDefaultEndpoint,
		coverEndpoint: coverArtDefaultEndpoint,
		now:           time.Now,
		interval:      musicBrainzInterval,
		searches:      make(map[string]searchLookup),
		covers:        make(map[string]coverLookup),
	}
	for _, option := range options {
		option(resolver)
	}
	return resolver
}

// Search returns the best recording match for artist and title. A track with no
// artist or no title is not searched: MusicBrainz indexes recordings by those
// two values, and a request without them would spend the rate limit on a guess.
//
// A search with no usable result is an empty Match and no error. An error means
// the service could not be asked, not that it recognized nothing.
func (r *MusicBrainz) Search(ctx context.Context, artist, title string) (Match, error) {
	artist = strings.TrimSpace(artist)
	title = strings.TrimSpace(title)
	if artist == "" || title == "" {
		return Match{}, nil
	}
	key := strings.ToLower(artist + "\x00" + title)
	r.cacheMu.Lock()
	entry, ok := r.searches[key]
	live := ok && r.now().Before(entry.expires)
	r.cacheMu.Unlock()
	if live {
		return entry.match, nil
	}

	query := url.Values{
		"query": {fmt.Sprintf(`artist:"%s" AND recording:"%s"`,
			escapeLucene(artist), escapeLucene(title))},
		"fmt":   {"json"},
		"limit": {strconv.Itoa(musicBrainzResultLimit)},
	}
	body, err := r.request(ctx, "GET", r.endpoint+"recording/?"+query.Encode())
	if err != nil {
		r.rememberSearch(key, Match{})
		return Match{}, err
	}

	var response struct {
		Recordings []musicBrainzRecording `json:"recordings"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		r.rememberSearch(key, Match{})
		return Match{}, fmt.Errorf("decode MusicBrainz response: %w", err)
	}
	match := bestMatch(response.Recordings, title)
	r.rememberSearch(key, match)
	return match, nil
}

// musicBrainzRecording is the part of a search result this package reads. The
// score is the provider's own relevance for the query, and the release groups
// are where a front cover may hang.
type musicBrainzRecording struct {
	ID    string `json:"id"`
	Score int    `json:"score"`
	Title string `json:"title"`
	// ArtistCredit is a list because a recording can credit several artists;
	// the first entry with an artist id is the one the card links.
	ArtistCredit []struct {
		Artist struct {
			ID string `json:"id"`
		} `json:"artist"`
	} `json:"artist-credit"`
	Releases []struct {
		ReleaseGroup struct {
			ID          string `json:"id"`
			PrimaryType string `json:"primary-type"`
		} `json:"release-group"`
	} `json:"releases"`
}

// bestMatch ranks the search results and constructs the public pages for the
// winner. The provider's score comes first; an exact title breaks a tie because
// a karaoke or cover version can share a score; a release group breaks the next
// tie because it is what the cover lookup needs. A result scoring below the
// floor is refused rather than published as a confident wrong match.
func bestMatch(recordings []musicBrainzRecording, title string) Match {
	best := -1
	for index, recording := range recordings {
		if !validMusicBrainzID(recording.ID) || recording.Score < musicBrainzScoreFloor {
			continue
		}
		if best < 0 || betterRecording(recording, recordings[best], title) {
			best = index
		}
	}
	if best < 0 {
		return Match{}
	}
	recording := recordings[best]
	match := Match{
		TrackURL:     fmt.Sprintf(musicBrainzPage, recording.ID),
		ReleaseGroup: releaseGroup(recording),
	}
	for _, credit := range recording.ArtistCredit {
		if validMusicBrainzID(credit.Artist.ID) {
			match.ArtistURL = fmt.Sprintf(musicBrainzArtistPage, credit.Artist.ID)
			break
		}
	}
	return match
}

// betterRecording reports whether a beats b for the card. It is a strict
// ordering so the earliest result survives an exact tie.
func betterRecording(a, b musicBrainzRecording, title string) bool {
	if a.Score != b.Score {
		return a.Score > b.Score
	}
	aExact := strings.EqualFold(strings.TrimSpace(a.Title), title)
	bExact := strings.EqualFold(strings.TrimSpace(b.Title), title)
	if aExact != bExact {
		return aExact
	}
	return releaseGroup(a) != "" && releaseGroup(b) == ""
}

// releaseGroup picks the release group a cover should come from. An album is
// preferred over a single or compilation because an album-level image is the
// one a listener recognizes for the track; the first group with an id is the
// fallback.
func releaseGroup(recording musicBrainzRecording) string {
	fallback := ""
	for _, release := range recording.Releases {
		id := release.ReleaseGroup.ID
		if !validMusicBrainzID(id) {
			continue
		}
		if release.ReleaseGroup.PrimaryType == "Album" {
			return id
		}
		if fallback == "" {
			fallback = id
		}
	}
	return fallback
}

// Cover returns the public front-500 image for a release group, or an empty
// string when it has none. The URL is linked, never downloaded: Cover asks the
// archive with HEAD and reads the status, and the answer is the canonical
// front-500 URL so Discord's image proxy fetches the bytes.
//
// A missing release group asks nothing. A 404 is the archive's "no front image"
// answer and is not an error; any other non-success status is.
func (r *MusicBrainz) Cover(ctx context.Context, releaseGroup string) (string, error) {
	if !validMusicBrainzID(releaseGroup) {
		return "", nil
	}
	if entry, ok := r.cover(releaseGroup); ok {
		return entry.image, nil
	}

	status, err := r.head(ctx, r.coverEndpoint+fmt.Sprintf(coverArtFront, releaseGroup))
	image := ""
	if err == nil && status == statusNotFound {
		r.rememberCover(releaseGroup, "")
		return "", nil
	}
	if err != nil {
		r.rememberCover(releaseGroup, "")
		return "", err
	}
	if !coverExists(status) {
		r.rememberCover(releaseGroup, "")
		return "", fmt.Errorf("Cover Art Archive returned HTTP %d", status)
	}
	image = r.coverEndpoint + fmt.Sprintf(coverArtFront, releaseGroup)
	r.rememberCover(releaseGroup, image)
	return image, nil
}

// coverExists reports whether a Cover Art Archive HEAD status means a front
// image exists. The archive redirects to the image host when it has one, and
// the redirect is deliberately not followed: the status is the answer, and the
// Location it names is not published.
func coverExists(status int) bool {
	switch status {
	case statusOK, statusMovedPermanently, statusFound,
		statusSeeOther, statusTemporaryRedirect, statusPermanentRedirect:
		return true
	}
	return false
}

// head issues one HEAD request. The host HTTP service follows redirects; a
// redirect still reports that the archive has a front image, and the published
// URL is always constructed from the configured Cover Art Archive root rather
// than taken from the redirect Location.
func (r *MusicBrainz) head(ctx context.Context, rawURL string) (int, error) {
	body, err := r.fetch(ctx, "HEAD", rawURL)
	return body.status, err
}

// request issues one GET request and returns its body, capped at
// MaxResponseSize. A status other than 200 is reported as a provider failure,
// because a search has no use for a body it could not decode.
func (r *MusicBrainz) request(ctx context.Context, method, rawURL string) ([]byte, error) {
	body, err := r.fetch(ctx, method, rawURL)
	if err != nil {
		return nil, err
	}
	if body.status != statusOK {
		return nil, &providerStatus{provider: "MusicBrainz", status: body.status}
	}
	return body.body, nil
}

// fetch is the one place that serializes, paces, and retries a request. The
// lock is held across the call so two overlapping lookups cannot reach the
// provider at once; the pacing then measures from the last attempt, and a 503
// or 429 is retried once after another interval.
//
// A non-success status is returned rather than raised, because the answer
// depends on the method: a 404 is the Cover Art Archive's "no front image",
// while any non-200 to a GET is a failure. The callers apply their own rule to
// the status they receive.
func (r *MusicBrainz) fetch(ctx context.Context, method, rawURL string) (responseBody, error) {
	r.requestMu.Lock()
	defer r.requestMu.Unlock()

	if r.singleAttempt {
		r.lastRequest = r.now()
		return r.once(ctx, method, rawURL)
	}

	var response responseBody
	for attempt := 0; attempt < 2; attempt++ {
		if err := r.pace(ctx); err != nil {
			return responseBody{}, err
		}
		body, err := r.once(ctx, method, rawURL)
		if err != nil {
			return responseBody{}, err
		}
		response = body
		if !retryableStatus(body.status) || attempt == 1 {
			break
		}
	}
	return response, nil
}

// responseBody carries the two halves of a response a caller may need: the
// status for a HEAD, the body for a GET.
type responseBody struct {
	status int
	body   []byte
}

// once performs a single request without pacing or retrying.
func (r *MusicBrainz) once(ctx context.Context, method, rawURL string) (responseBody, error) {
	if r.fetcher == nil {
		return responseBody{}, errors.New("MusicBrainz request failed")
	}
	response, err := r.fetcher.Fetch(ctx, FetchRequest{
		Method:  method,
		URL:     rawURL,
		Headers: map[string]string{"User-Agent": musicBrainzAgent, "Accept": "application/json"},
	})
	if err != nil {
		return responseBody{}, errors.New("MusicBrainz request failed")
	}
	if response.Status != statusOK {
		return responseBody{status: response.Status}, nil
	}
	body := response.Body
	if len(body) > MaxResponseSize {
		body = body[:MaxResponseSize]
	}
	return responseBody{status: response.Status, body: body}, nil
}

// providerStatus is a non-success status from a provider, tagged with the
// service so the resolver's log line names which one answered badly.
type providerStatus struct {
	provider string
	status   int
}

// Error renders the provider and the status line it returned.
func (e *providerStatus) Error() string {
	return fmt.Sprintf("%s returned HTTP %d %s", e.provider, e.status,
		statusText(e.status))
}

// retryableStatus reports whether a status is worth one more attempt. It is
// 429 and 5xx: the request may succeed later, and the caller retries once.
func retryableStatus(status int) bool {
	return status == statusTooManyRequests ||
		status >= statusInternalServerError
}

// PaceWait reports how long the caller must wait before the next provider
// request is allowed. It is used by the incremental resolver, which cannot
// sleep inside a guest callback.
func (r *MusicBrainz) PaceWait() time.Duration {
	r.requestMu.Lock()
	defer r.requestMu.Unlock()
	if r.interval <= 0 {
		return 0
	}
	if wait := r.interval - r.now().Sub(r.lastRequest); wait > 0 {
		return wait
	}
	return 0
}

// pace waits until the minimum interval has elapsed since the previous request,
// or returns the context's error if the wait is cancelled.
func (r *MusicBrainz) pace(ctx context.Context) error {
	if wait := r.interval - r.now().Sub(r.lastRequest); wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	r.lastRequest = r.now()
	return nil
}

// rememberSearch records a search answer. A match is held for CacheTTL; no
// match is retried after FailureRetry, like every other miss in this package.
func (r *MusicBrainz) rememberSearch(key string, match Match) {
	r.cacheMu.Lock()
	defer r.cacheMu.Unlock()
	r.forget()
	expires := r.now().Add(FailureRetry)
	if match.TrackURL != "" {
		expires = r.now().Add(CacheTTL)
	}
	r.searches[key] = searchLookup{match: match, expires: expires}
}

// rememberCover records a cover answer with the same split: an image is held
// for CacheTTL, its absence is retried after FailureRetry.
func (r *MusicBrainz) rememberCover(releaseGroup, image string) {
	r.cacheMu.Lock()
	defer r.cacheMu.Unlock()
	r.forget()
	r.covers[releaseGroup] = coverLookup{image: image, expires: r.now().Add(coverExpiry(image))}
}

// cover returns a remembered cover answer that is still live. The second value
// is false for a missing or expired entry, which is the caller's cue to ask.
func (r *MusicBrainz) cover(releaseGroup string) (coverLookup, bool) {
	r.cacheMu.Lock()
	defer r.cacheMu.Unlock()
	entry, ok := r.covers[releaseGroup]
	if !ok || !r.now().Before(entry.expires) {
		return coverLookup{}, false
	}
	return entry, true
}

// coverExpiry is the TTL for a remembered cover answer.
func coverExpiry(image string) time.Duration {
	if image != "" {
		return CacheTTL
	}
	return FailureRetry
}

// forget drops expired entries so the maps only hold live answers. The caller
// holds cacheMu.
func (r *MusicBrainz) forget() {
	now := r.now()
	for key, entry := range r.searches {
		if !now.Before(entry.expires) {
			delete(r.searches, key)
		}
	}
	for key, entry := range r.covers {
		if !now.Before(entry.expires) {
			delete(r.covers, key)
		}
	}
}

// escapeLucene escapes the query language's metacharacters so an artist or
// title is searched for literally rather than interpreted as query syntax.
func escapeLucene(value string) string {
	var escaped strings.Builder
	for _, character := range value {
		if strings.ContainsRune(musicBrainzEscape, character) {
			escaped.WriteRune('\\')
		}
		escaped.WriteRune(character)
	}
	return escaped.String()
}

// validMusicBrainzID reports whether id is a MusicBrainz identifier: a UUID in
// its canonical 8-4-4-4-12 hexadecimal form. The value is placed in a URL this
// package constructs, so the check is what keeps a malformed response from
// injecting a path.
func validMusicBrainzID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for index, character := range id {
		switch index {
		case 8, 13, 18, 23:
			if character != '-' {
				return false
			}
		default:
			if !isHexDigit(character) {
				return false
			}
		}
	}
	return true
}

// isHexDigit reports whether character is an ASCII hexadecimal digit.
func isHexDigit(character rune) bool {
	return (character >= '0' && character <= '9') ||
		(character >= 'a' && character <= 'f') ||
		(character >= 'A' && character <= 'F')
}
