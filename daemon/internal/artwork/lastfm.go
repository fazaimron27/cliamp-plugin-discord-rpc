// Package artwork resolves public album artwork URLs.
package artwork

// This file is the Last.fm half of artwork resolution: it asks track.getInfo
// for a track's image over HTTPS and remembers each answer with an expiry, so a
// resolved URL is reused and an empty answer is retried rather than refetched
// on every track change. The absence of artwork is reported as an empty string
// with no error, because Last.fm returning nothing is not a failure.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/tracklink"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/version"
)

const (
	maxResponseSize = 1 << 20
	// failureRetry is how long "no artwork yet" stands before the track is asked
	// about again. A failed request and a response carrying no usable image are
	// the same state of knowledge — Last.fm did not supply a URL — so they are
	// held for the same interval.
	failureRetry = 30 * time.Second
	// cacheTTL bounds how long a resolved URL is reused. Far longer than
	// failureRetry, because a URL is knowledge about the track rather than about
	// the moment, and it is also what bounds the map: only tracks looked up
	// within this window can still be held.
	cacheTTL = time.Hour
)

// APIError is a failure Last.fm reported in its own protocol rather than as a
// bare HTTP status: an error object inside a 200 response, or the same envelope
// read from the body of a non-200 one. Code is Last.fm's numeric error code,
// Message its prose, and Status the HTTP status the failure arrived with (zero
// when the response was a 200).
//
// The type exists because the code is what names the condition. Error 33 is the
// Pro gate, 10 a rejected key, and 26 a suspended one; the message is prose
// Last.fm may reword, so a caller that has to tell "this client was refused"
// from "this track has no artwork" cannot key on the text alone.
type APIError struct {
	Code    int
	Message string
	Status  int
}

// Error renders the code when Last.fm supplied one and the HTTP status
// otherwise, so a 403 with an envelope reads as "Last.fm error 33: ..." while a
// 500 that returned HTML still reads as the status line it was.
func (e *APIError) Error() string {
	if e.Code != 0 {
		if e.Message != "" {
			return fmt.Sprintf("Last.fm error %d: %s", e.Code, e.Message)
		}
		return fmt.Sprintf("Last.fm error %d", e.Code)
	}
	if e.Status != 0 {
		return fmt.Sprintf("Last.fm returned HTTP %d %s", e.Status, http.StatusText(e.Status))
	}
	return "Last.fm request failed"
}

// IsUnavailable reports whether err means Last.fm refused this client rather
// than answering about the track. The rejected and suspended key codes and the
// Pro gate are the three it uses, and 401/402/403 are the statuses; both are
// checked because a refusal can arrive either way. A 429 or a 5xx is not this:
// it is a provider that failed, and a later request may succeed.
func IsUnavailable(err error) bool {
	var failure *APIError
	if !errors.As(err, &failure) {
		return false
	}
	switch failure.Code {
	case 10, 26, 33:
		return true
	}
	switch failure.Status {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden:
		return true
	}
	return false
}

// apiError reads Last.fm's error envelope. A response without a non-zero error
// carries no failure — track.getInfo returns the track object and no error
// field on success — and a body that is not JSON is left to the caller, whose
// status line or decode error is the more honest report.
func apiError(body []byte) *APIError {
	var envelope struct {
		Error   int    `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil || envelope.Error == 0 {
		return nil
	}
	return &APIError{Code: envelope.Error, Message: envelope.Message}
}

// lookup is what the resolver knows about one track — the public pages Last.fm
// reported for it, or the absence of them — and when that stops being worth
// repeating.
type lookup struct {
	info    TrackInfo
	expires time.Time
}

// TrackInfo is what one catalog lookup yields: a public image URL, the public
// pages for the track and its artist, and which catalog supplied the pages. An
// empty field means the catalog supplied nothing usable for it, which is not an
// error.
//
// The three arrive together in one response, so reading the two pages costs no
// request the artwork did not already make. They are comparable, which is how
// remember tells a real answer from an empty one.
type TrackInfo struct {
	Image     string
	TrackURL  string
	ArtistURL string
	// Source names the catalog TrackURL and ArtistURL came from, so the card's
	// button can say which service it opens. It is empty when neither page was
	// supplied, and Last.fm's lookup sets it only when it found pages.
	Source string
}

// SourceLastFM and SourceMusicBrainz name the two catalogs that can supply the
// track and artist pages. Their button carries the same "Open in" verb as every
// other destination: the page is opened rather than played, and the verb claims
// nothing about playback.
const (
	SourceLastFM      = "Last.fm"
	SourceMusicBrainz = "MusicBrainz"
)

// live reports whether an entry is still worth serving. Serving and pruning ask
// the same question through this one method, so the entry it stops serving is
// the entry it drops.
func (l lookup) live(now time.Time) bool {
	return now.Before(l.expires)
}

// LastFM resolves track artwork through Last.fm's track.getInfo endpoint. It
// remembers what it learns with an expiry: a hit is reused, a miss is retried.
type LastFM struct {
	apiKey   string
	endpoint string
	client   *http.Client
	now      func() time.Time

	// mu guards known. A track change can start a lookup while the previous
	// track's lookup is still in flight, so two Resolve calls can overlap; the
	// map is the only shared state they touch.
	mu    sync.Mutex
	known map[string]lookup
}

// Option customizes a Last.fm resolver. The defaults are suitable for normal
// use; options are useful for proxies, custom transports, and tests.
type Option func(*LastFM)

// WithEndpoint overrides the Last.fm API endpoint.
func WithEndpoint(endpoint string) Option {
	return func(resolver *LastFM) { resolver.endpoint = endpoint }
}

// WithHTTPClient overrides the HTTP client used for artwork requests.
func WithHTTPClient(client *http.Client) Option {
	return func(resolver *LastFM) { resolver.client = client }
}

// WithClock overrides the clock that decides when a remembered lookup expires.
func WithClock(now func() time.Time) Option {
	return func(resolver *LastFM) { resolver.now = now }
}

// NewLastFM returns a resolver for the given API key. The options override the
// defaults it sets up: Last.fm's public track.getInfo endpoint, an HTTP client
// with a four-second timeout, and the real clock.
func NewLastFM(apiKey string, options ...Option) *LastFM {
	resolver := &LastFM{
		apiKey:   apiKey,
		endpoint: "https://ws.audioscrobbler.com/2.0/",
		client:   &http.Client{Timeout: 4 * time.Second},
		known:    make(map[string]lookup),
		now:      time.Now,
	}
	for _, option := range options {
		option(resolver)
	}
	return resolver
}

// remember records what a lookup found. An answer naming an image is held for
// cacheTTL; an answer without one is retried after failureRetry, because it
// describes a moment rather than the track.
//
// The expiry is keyed on the image rather than on "any field is set". That
// keeps the request cadence exactly what it was before the two page URLs were
// read: a response that carries pages but no artwork is still retried on the
// retry window, so the URLs ride along on requests that were already going to
// happen rather than causing new ones.
func (r *LastFM) remember(key string, info TrackInfo) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.forget()
	expires := r.now().Add(failureRetry)
	if info.Image != "" {
		expires = r.now().Add(cacheTTL)
	}
	r.known[key] = lookup{info: info, expires: expires}
}

// forget drops every lookup that has expired, so the map holds only live
// entries. It runs on write rather than on a timer because a lookup is the only
// thing that adds one, and the TTLs keep the map small enough for the scan: only
// tracks looked up in the last cacheTTL can be present. The caller holds mu.
func (r *LastFM) forget() {
	now := r.now()
	for key, entry := range r.known {
		if !entry.live(now) {
			delete(r.known, key)
		}
	}
}

// Resolve returns the public pages Last.fm reports for a track: the largest
// valid HTTPS image, and the track and artist pages that arrive in the same
// response. A refusal can also arrive as HTTP 200 with an error object and no
// track, which the track decode below would otherwise read as "no artwork"; it
// is returned as an APIError instead.
func (r *LastFM) Resolve(ctx context.Context, artist, title string) (TrackInfo, error) {
	if r.apiKey == "" || strings.TrimSpace(artist) == "" || strings.TrimSpace(title) == "" {
		return TrackInfo{}, nil
	}
	key := strings.ToLower(strings.TrimSpace(artist) + "\x00" + strings.TrimSpace(title))
	r.mu.Lock()
	entry, ok := r.known[key]
	live := ok && entry.live(r.now())
	r.mu.Unlock()
	if live {
		return entry.info, nil
	}

	body, err := r.get(ctx, url.Values{
		"method":      {"track.getInfo"},
		"api_key":     {r.apiKey},
		"artist":      {artist},
		"track":       {title},
		"autocorrect": {"1"},
		"format":      {"json"},
	})
	if err != nil {
		return TrackInfo{}, r.failed(key, err)
	}
	if failure := apiError(body); failure != nil {
		return TrackInfo{}, r.failed(key, failure)
	}

	var result struct {
		Track struct {
			URL    string `json:"url"`
			Artist struct {
				URL string `json:"url"`
			} `json:"artist"`
			Album struct {
				Images []struct {
					URL string `json:"#text"`
				} `json:"image"`
			} `json:"album"`
		} `json:"track"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return TrackInfo{}, r.failed(key, fmt.Errorf("decode Last.fm response: %w", err))
	}
	image := ""
	for _, candidate := range result.Track.Album.Images {
		if valid := lastFMURL(candidate.URL); valid != "" {
			image = valid
		}
	}
	info := TrackInfo{
		Image:     image,
		TrackURL:  lastFMURL(result.Track.URL),
		ArtistURL: lastFMURL(result.Track.Artist.URL),
	}
	if info.TrackURL != "" || info.ArtistURL != "" {
		info.Source = SourceLastFM
	}
	r.remember(key, info)
	return info, nil
}

// Enabled reports whether an API key is configured. It is what lets the
// resolver tell a keyless install from a lookup that found nothing, so it can
// skip the request and go straight to the keyless catalog.
func (r *LastFM) Enabled() bool {
	return r != nil && r.apiKey != ""
}

// lastFMURL returns raw only when it is a URL this daemon may publish and it
// names a host, and an empty string for anything else. Every URL in a response
// goes through this, so the three fields are held to one rule.
//
// Discord rejects the entire activity when a single field is a malformed URL,
// which would cost the card its artwork as well as the link. A value we cannot
// vouch for is therefore dropped here, where dropping it costs nothing.
//
// The host requirement is this site's own: a Last.fm payload is the one place
// a URL is republished with nothing else checking it, so "https:///x" has to
// be refused here rather than by an allowlist downstream.
func lastFMURL(raw string) string {
	parsed, ok := tracklink.PublishableHTTPS(raw)
	if !ok || parsed.Host == "" {
		return ""
	}
	return raw
}

// failed remembers a lookup that produced no artwork and returns the error
// unchanged for the caller to report.
func (r *LastFM) failed(key string, err error) error {
	r.remember(key, TrackInfo{})
	return err
}

// get performs one Last.fm request and returns its body, capped at
// maxResponseSize. Resolve and Validate both go through it so the request shape
// — URL, header, size limit — and the policy on what an error may say are stated
// once rather than twice.
//
// A non-200 response is read too, under the same cap, because Last.fm names the
// reason in the body: a Pro-less key is a 403 carrying error 33, not a bare
// status. A body that is not an error envelope still yields an APIError, with
// only the status set, so every non-200 answer is one type the caller can
// inspect.
//
// The errors deliberately do not wrap what they came from. Both the
// request-building error and the transport error embed the request URL, and the
// URL carries the API key; the daemon logs these, so wrapping either would put
// the key in the journal. Validate used to collapse them for exactly that
// reason, ten lines away from Resolve passing the same error straight through.
func (r *LastFM) get(ctx context.Context, query url.Values) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, r.endpoint+"?"+query.Encode(), nil)
	if err != nil {
		return nil, errors.New("build Last.fm request")
	}
	request.Header.Set("User-Agent", version.UserAgent)
	response, err := r.client.Do(request)
	if err != nil {
		return nil, errors.New("Last.fm request failed")
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseSize))
	if err != nil {
		if response.StatusCode != http.StatusOK {
			return nil, &APIError{Status: response.StatusCode}
		}
		return nil, errors.New("read Last.fm response")
	}
	if response.StatusCode != http.StatusOK {
		failure := apiError(body)
		if failure == nil {
			failure = &APIError{}
		}
		failure.Status = response.StatusCode
		return nil, failure
	}
	return body, nil
}

// probeArtist and probeTrack identify the track Validate asks Last.fm about. Any
// track with a populated record works: the question being answered is whether
// the API accepts the key, which it settles before looking the track up.
const (
	probeArtist = "Cher"
	probeTrack  = "Believe"
)

// Validate performs one request and reports whether Last.fm accepts the
// configured API key. A missing key is the caller's concern, not this method's.
//
// This is a probe rather than a lookup, so it deliberately bypasses r.known. A
// diagnostic has to report the state of the key, not the state of the cache.
//
// A rejected key usually arrives as an error object inside an HTTP 200 response,
// and the Pro gate as a 403 carrying the same object; both are read by apiError
// and returned as an APIError. The daemon logs the result, so the failure is
// reported by code and message rather than as a bare status. A 200 that is not a
// JSON object is a broken endpoint rather than a good key, so it is reported as a
// decode error instead of accepted.
func (r *LastFM) Validate(ctx context.Context) error {
	body, err := r.get(ctx, url.Values{
		"method":  {"track.getInfo"},
		"api_key": {r.apiKey},
		"artist":  {probeArtist},
		"track":   {probeTrack},
		"format":  {"json"},
	})
	if err != nil {
		return err
	}
	if failure := apiError(body); failure != nil {
		return failure
	}
	var probe struct{}
	if err := json.Unmarshal(body, &probe); err != nil {
		return fmt.Errorf("decode Last.fm response: %w", err)
	}
	return nil
}
