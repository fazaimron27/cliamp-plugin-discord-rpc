package artwork

// This file is the SoundCloud half of artwork resolution: the provider's own
// cover for a SoundCloud track. It exists because the two catalog tiers can
// both miss — Last.fm's image is Pro-gated and MusicBrainz answers 503 when it
// is busy — while the track's page already carries the image. SoundCloud
// publishes it in the page's public oEmbed document, which needs no key and
// names the track by its own URL, so the answer is exact rather than a search
// match.
//
// Only a SoundCloud track asks. Every other path is refused by
// tracklink.SoundCloudTrack before a request is built, so this source costs
// nothing on the cards it cannot help. A result is remembered like the other
// catalogs: a URL for an hour, its absence for thirty seconds. A 404 is "no
// art", a 5xx is a named failure, and both are left to the caller to report.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/tracklink"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/version"
)

const (
	// soundCloudDefaultEndpoint is the public oEmbed document endpoint, not the
	// API: no client id and no key are involved, which is what makes a
	// SoundCloud cover available on a keyless daemon.
	soundCloudDefaultEndpoint = "https://soundcloud.com/oembed"

	// soundCloudAgent identifies the daemon the way the MusicBrainz agent does.
	// The endpoint serves public embeds, so the string is courtesy rather than
	// a requirement.
	soundCloudAgent = version.UserAgent +
		" (https://github.com/fazaimron27/cliamp-plugin-discord-rpc)"
)

// SoundCloud resolves a SoundCloud track's own artwork. It asks the public
// oEmbed document once per track and remembers the answer.
type SoundCloud struct {
	endpoint string
	client   *http.Client
	now      func() time.Time

	mu    sync.Mutex
	known map[string]soundCloudLookup
}

// soundCloudLookup is a remembered answer and when it stops being worth
// serving.
type soundCloudLookup struct {
	image   string
	expires time.Time
}

// SoundCloudOption customizes a SoundCloud resolver. The defaults are the
// public endpoint, a client with a four-second timeout, and the real clock.
type SoundCloudOption func(*SoundCloud)

// WithSoundCloudEndpoint overrides the oEmbed endpoint.
func WithSoundCloudEndpoint(endpoint string) SoundCloudOption {
	return func(resolver *SoundCloud) { resolver.endpoint = endpoint }
}

// WithSoundCloudClient overrides the HTTP client.
func WithSoundCloudClient(client *http.Client) SoundCloudOption {
	return func(resolver *SoundCloud) { resolver.client = client }
}

// WithSoundCloudClock overrides the clock that decides when a remembered
// answer expires.
func WithSoundCloudClock(now func() time.Time) SoundCloudOption {
	return func(resolver *SoundCloud) { resolver.now = now }
}

// NewSoundCloud returns a resolver for the public oEmbed endpoint.
func NewSoundCloud(options ...SoundCloudOption) *SoundCloud {
	resolver := &SoundCloud{
		endpoint: soundCloudDefaultEndpoint,
		client:   &http.Client{Timeout: 4 * time.Second},
		now:      time.Now,
		known:    make(map[string]soundCloudLookup),
	}
	for _, option := range options {
		option(resolver)
	}
	return resolver
}

// Artwork returns the track's own cover, or an empty string when path is not a
// SoundCloud track or the document names no usable image. An error means the
// provider could not be asked; it is reported so a failure is not mistaken for
// a track without art.
//
// The thumbnail goes through artworkURL rather than being trusted for having
// arrived from SoundCloud: the document is provider-supplied, and the host
// allowlist is what keeps a redirect or a reworded field from putting an
// unverified destination on the card.
func (r *SoundCloud) Artwork(ctx context.Context, path string) (string, error) {
	trackURL, ok := tracklink.SoundCloudTrack(path)
	if !ok {
		return "", nil
	}
	if image, ok := r.remembered(trackURL); ok {
		return image, nil
	}

	query := url.Values{"format": {"json"}, "url": {trackURL}}
	body, status, err := r.get(ctx, r.endpoint+"?"+query.Encode())
	if err != nil {
		r.remember(trackURL, "")
		return "", err
	}
	if status == http.StatusNotFound {
		r.remember(trackURL, "")
		return "", nil
	}
	if status != http.StatusOK {
		r.remember(trackURL, "")
		return "", &providerStatus{provider: "SoundCloud", status: status}
	}

	var document struct {
		ThumbnailURL string `json:"thumbnail_url"`
	}
	if err := json.Unmarshal(body, &document); err != nil {
		r.remember(trackURL, "")
		return "", errors.New("decode SoundCloud response")
	}
	image := artworkURL(document.ThumbnailURL)
	r.remember(trackURL, image)
	return image, nil
}

// get performs one request and returns the body with the status it arrived
// with. A non-200 is returned rather than raised, because 404 means "no art"
// while any other failure is reported.
func (r *SoundCloud) get(ctx context.Context, rawURL string) ([]byte, int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, errors.New("build SoundCloud request")
	}
	request.Header.Set("User-Agent", soundCloudAgent)
	request.Header.Set("Accept", "application/json")
	response, err := r.client.Do(request)
	if err != nil {
		return nil, 0, errors.New("SoundCloud request failed")
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxResponseSize))
		return nil, response.StatusCode, nil
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseSize))
	if err != nil {
		return nil, response.StatusCode, errors.New("read SoundCloud response")
	}
	return body, response.StatusCode, nil
}

// remembered returns a live answer. The entry is dropped when it has expired,
// so the map holds only tracks looked up within the TTLs.
func (r *SoundCloud) remembered(trackURL string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.known[trackURL]
	if !ok || !r.now().Before(entry.expires) {
		delete(r.known, trackURL)
		return "", false
	}
	return entry.image, true
}

// remember records what a lookup found. An answer naming an image is held for
// cacheTTL; an answer without one is retried after failureRetry, because it
// describes a moment rather than the track.
func (r *SoundCloud) remember(trackURL, image string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.forget()
	expires := r.now().Add(failureRetry)
	if image != "" {
		expires = r.now().Add(cacheTTL)
	}
	r.known[trackURL] = soundCloudLookup{image: image, expires: expires}
}

// forget drops every lookup that has expired. It runs on write rather than on a
// timer because a lookup is the only thing that adds one, and the TTLs keep the
// map small enough for the scan. The caller holds mu.
func (r *SoundCloud) forget() {
	now := r.now()
	for key, entry := range r.known {
		if !now.Before(entry.expires) {
			delete(r.known, key)
		}
	}
}
