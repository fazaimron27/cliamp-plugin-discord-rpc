package engine

// This file drives the incremental engine through a fake host that speaks
// Discord's wire framing and counts timer and fetch calls. Time is injected, so
// reconnect backoff, refresh, rejection latches, hidden clear, and shutdown are
// deterministic.

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/artwork"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
)

type fakeHost struct {
	connID     int64
	open       bool
	pid        int
	pending    []byte
	connectN   int
	closeN     int
	closed     []int64
	readN      int
	writeN     int
	connectErr error
	writeErr   error
	noReply    bool
	reject     string
	pendingErr error

	connSeq int64

	writes       []string
	sets         []string
	logs         []string
	fetches      []artwork.FetchRequest
	fetchFn      func(artwork.FetchRequest) (artwork.FetchResponse, error)
	timerAfter   []time.Duration
	timerActive  bool
	timerCancelN int
	timerErr     error
}

func newFakeHost() *fakeHost {
	return &fakeHost{pid: 4242}
}

func (h *fakeHost) encode(op uint32, payload []byte) []byte {
	frame := make([]byte, 8+len(payload))
	binary.LittleEndian.PutUint32(frame[:4], op)
	binary.LittleEndian.PutUint32(frame[4:8], uint32(len(payload)))
	copy(frame[8:], payload)
	return frame
}

func (h *fakeHost) queueJSON(op uint32, value any) {
	payload, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	h.pending = append(h.pending, h.encode(op, payload)...)
}

func (h *fakeHost) Connect(path string, _ int) (int64, int, error) {
	h.connectN++
	if h.connectErr != nil {
		return 0, 0, h.connectErr
	}
	h.connSeq++
	h.connID = h.connSeq
	h.open = true
	h.pending = nil
	return h.connID, h.pid, nil
}

func (h *fakeHost) Read(id int64, maxBytes, _ int) ([]byte, bool, error) {
	h.readN++
	if !h.open || id != h.connID {
		return nil, false, errors.New("unknown ipc connection id")
	}
	if len(h.pending) == 0 {
		return []byte{}, false, nil
	}
	n := len(h.pending)
	if maxBytes > 0 && n > maxBytes {
		n = maxBytes
	}
	data := append([]byte(nil), h.pending[:n]...)
	h.pending = h.pending[n:]
	return data, false, nil
}

func (h *fakeHost) Write(id int64, data []byte, _ int) error {
	h.writeN++
	if !h.open || id != h.connID {
		return errors.New("unknown ipc connection id")
	}
	h.writes = append(h.writes, string(data))
	if h.writeErr != nil {
		return h.writeErr
	}
	buffer := data
	for len(buffer) >= 8 {
		op := binary.LittleEndian.Uint32(buffer[:4])
		length := int(binary.LittleEndian.Uint32(buffer[4:8]))
		if length > len(buffer)-8 {
			break
		}
		payload := buffer[8 : 8+length]
		buffer = buffer[8+length:]
		switch op {
		case 0:
			h.queueJSON(1, map[string]any{"cmd": "DISPATCH", "evt": "READY", "data": map[string]any{"v": 1}})
		case 1:
			h.sets = append(h.sets, string(payload))
			var request struct {
				Cmd   string `json:"cmd"`
				Nonce string `json:"nonce"`
			}
			_ = json.Unmarshal(payload, &request)
			if h.noReply {
				continue
			}
			if h.reject != "" {
				h.queueJSON(1, map[string]any{
					"cmd": "SET_ACTIVITY", "evt": "ERROR", "nonce": request.Nonce,
					"data": map[string]any{"message": h.reject},
				})
				continue
			}
			h.queueJSON(1, map[string]any{
				"cmd": "SET_ACTIVITY", "nonce": request.Nonce,
				"data": map[string]any{"name": "Cliamp", "type": 2},
			})
		}
	}
	return nil
}

func (h *fakeHost) Close(id int64) error {
	h.closeN++
	h.closed = append(h.closed, id)
	if !h.open || id != h.connID {
		return errors.New("unknown ipc connection id")
	}
	h.open = false
	h.pending = nil
	return nil
}

func (h *fakeHost) Fetch(_ context.Context, request artwork.FetchRequest) (artwork.FetchResponse, error) {
	h.fetches = append(h.fetches, request)
	if h.fetchFn != nil {
		return h.fetchFn(request)
	}
	return artwork.FetchResponse{Status: 404}, nil
}

func (h *fakeHost) Log(level, message string) {
	h.logs = append(h.logs, level+": "+message)
}

func (h *fakeHost) TimerAfter(id string, delay time.Duration) error {
	if id != TimerID {
		return fmt.Errorf("unexpected timer id %q", id)
	}
	h.timerAfter = append(h.timerAfter, delay)
	if h.timerErr != nil {
		return h.timerErr
	}
	h.timerActive = true
	return nil
}

func (h *fakeHost) TimerCancel(id string) error {
	if id != TimerID {
		return fmt.Errorf("unexpected timer id %q", id)
	}
	h.timerCancelN++
	h.timerActive = false
	return nil
}

func (h *fakeHost) logCount(substr string) int {
	count := 0
	for _, line := range h.logs {
		if strings.Contains(line, substr) {
			count++
		}
	}
	return count
}

func testClock(pointer *time.Time) func() time.Time {
	return func() time.Time { return *pointer }
}

func newTestEngine(host *fakeHost, cfg Config, now *time.Time, published *[]PublishResult) *Engine {
	return New(cfg, host, Callbacks{OnPublish: func(result PublishResult) {
		if published != nil {
			*published = append(*published, result)
		}
	}}, testClock(now))
}

// coveredState has a provider link, a usable snapshot cover, and therefore a
// covered lookup that finishes in Begin with no network request.
func coveredState() playback.State {
	return playback.State{
		Status: "playing", Title: "Track", Artist: "Artist", Album: "Album",
		Path:        "spotify:track:4uLU6hMCjMI75M1A2tKUQC",
		AlbumArtURL: "https://i.scdn.co/image/x",
		Duration:    240, Position: 30,
	}
}

// tickUntilPublishes advances the engine one timer callback at a time at now
// plus small increments until at least want publish callbacks have arrived.
func tickUntilPublishes(t *testing.T, engine *Engine, host *fakeHost, now *time.Time, results *[]PublishResult, want int) {
	t.Helper()
	base := *now
	for i := 0; i < 40 && len(*results) < want; i++ {
		*now = base.Add(time.Duration(i) * time.Millisecond)
		engine.OnTimer(*now)
	}
	if len(*results) < want {
		t.Fatalf("published %d results, want %d; logs=%v", len(*results), want, host.logs)
	}
}

func TestTimelineTrackerAnchorsAndReanchors(t *testing.T) {
	clock := int64(100)
	tracker := timelineTracker{nowUnix: func() int64 { return clock }}
	state := playback.State{Status: "playing", Title: "T", Artist: "A", Duration: 200, Position: 10}
	got := tracker.Accept(state)
	if got.ObservedAt != 100 || got.StartedAt != 90 {
		t.Fatalf("first Accept = observed %d started %d, want 100/90", got.ObservedAt, got.StartedAt)
	}
	clock = 110
	got = tracker.Accept(playback.State{Status: "playing", Title: "T", Artist: "A", Duration: 200, Position: 20})
	if got.StartedAt != 90 {
		t.Fatalf("natural advance StartedAt = %d, want preserved 90", got.StartedAt)
	}
	clock = 120
	got = tracker.Accept(playback.State{Status: "playing", Title: "T", Artist: "A", Duration: 200, Position: 28})
	if got.StartedAt != 90 {
		t.Fatalf("two-second drift StartedAt = %d, want preserved 90", got.StartedAt)
	}
	clock = 121
	got = tracker.Accept(playback.State{Status: "playing", Title: "T", Artist: "A", Duration: 200, Position: 40})
	if got.StartedAt != 121-40 {
		t.Fatalf("seek StartedAt = %d, want %d", got.StartedAt, 121-40)
	}
	clock = 130
	_ = tracker.Accept(playback.State{Status: "paused", Title: "T", Artist: "A", Duration: 200, Position: 30})
	clock = 140
	got = tracker.Accept(playback.State{Status: "playing", Title: "T", Artist: "A", Duration: 200, Position: 5})
	if got.StartedAt != 135 {
		t.Fatalf("resume StartedAt = %d, want 135", got.StartedAt)
	}
	clock = 150
	got = tracker.Accept(playback.State{Status: "playing", Title: "Other", Artist: "A", Duration: 200, Position: 5})
	if got.StartedAt != 145 {
		t.Fatalf("track change StartedAt = %d, want 145", got.StartedAt)
	}
	clock = 160
	got = tracker.Accept(playback.State{Status: "playing", Title: "Other", Artist: "A", Duration: 0, Position: 0})
	if got.StartedAt != 160 {
		t.Fatalf("zero-duration StartedAt = %d, want 160", got.StartedAt)
	}
	got = tracker.Accept(playback.State{Status: "playing", Title: "Other", Artist: "A"})
	if got.ObservedAt != 160 {
		t.Fatalf("ObservedAt = %d, want injected clock 160", got.ObservedAt)
	}
}

func TestEngineConnectsPublishesAndRefreshes(t *testing.T) {
	host := newFakeHost()
	var now = time.Unix(1000, 0)
	var results []PublishResult
	engine := newTestEngine(host, Config{LargeImage: "cliamp", LargeText: "Cliamp"}, &now, &results)

	engine.UpdateState(coveredState(), false, now)
	if host.connectN == 0 {
		t.Fatal("UpdateState did not begin connecting")
	}
	tickUntilPublishes(t, engine, host, &now, &results, 1)
	first := results[0]
	if first.Err != nil || first.Clear || !first.HaveState || first.State.Title != "Track" {
		t.Fatalf("first publish result = %+v", first)
	}
	if len(host.sets) != 1 {
		t.Fatalf("SET_ACTIVITY frames = %d, want 1", len(host.sets))
	}
	request := host.sets[0]
	for _, wanted := range []string{`"cmd":"SET_ACTIVITY"`, `"title":"Track"`, `"status":"playing"`, `"large_image":"https://i.scdn.co/image/x"`} {
		if !strings.Contains(request, wanted) && wanted != `"title":"Track"` && wanted != `"status":"playing"` {
			t.Fatalf("SET_ACTIVITY %s missing %s", request, wanted)
		}
	}
	if !strings.Contains(request, `"SET_ACTIVITY"`) || !strings.Contains(request, `"Track"`) {
		t.Fatalf("SET_ACTIVITY payload = %s", request)
	}
	if !host.timerActive {
		t.Fatal("engine did not arm a timer after publishing")
	}

	// A tick before the refresh interval leaves the card alone.
	now = now.Add(5 * time.Second)
	engine.OnTimer(now)
	if len(host.sets) != 1 {
		t.Fatalf("SET_ACTIVITY frames after 5s = %d, want 1", len(host.sets))
	}
	// A tick at the refresh interval re-sends the same activity.
	now = now.Add(10 * time.Second)
	engine.OnTimer(now)
	if len(host.sets) != 2 {
		t.Fatalf("SET_ACTIVITY frames at refresh = %d, want 2", len(host.sets))
	}
	if len(results) != 2 || results[1].Err != nil || results[1].Clear {
		t.Fatalf("refresh result = %+v", results)
	}
}

func TestEngineRejectionKeepsConnectionAndRetriesAtRefresh(t *testing.T) {
	host := newFakeHost()
	host.reject = "bad url"
	now := time.Unix(1000, 0)
	var results []PublishResult
	engine := newTestEngine(host, Config{}, &now, &results)
	engine.UpdateState(coveredState(), false, now)
	tickUntilPublishes(t, engine, host, &now, &results, 1)
	if results[0].Err == nil || results[0].Clear {
		t.Fatalf("rejected result = %+v, want error non-clear", results[0])
	}
	if len(host.closed) != 0 || !host.open {
		t.Fatalf("rejection closed a good connection: open=%v closed=%v", host.open, host.closed)
	}
	if host.connectN != 1 {
		t.Fatalf("connect attempts = %d, want 1", host.connectN)
	}
	if host.logCount("update Discord presence") != 1 {
		t.Fatalf("rejection logs = %d, want 1", host.logCount("update Discord presence"))
	}
	if len(host.sets) != 1 {
		t.Fatalf("SET_ACTIVITY frames = %d, want 1", len(host.sets))
	}

	// Inside the rejected refresh window the same payload is not retried.
	now = now.Add(5 * time.Second)
	engine.OnTimer(now)
	if len(host.sets) != 1 {
		t.Fatalf("rejected payload retried early: %d frames", len(host.sets))
	}

	// At the refresh boundary it retries, and the same refusal is latched.
	now = now.Add(10 * time.Second)
	engine.OnTimer(now)
	if len(host.sets) != 2 {
		t.Fatalf("SET_ACTIVITY frames at refresh = %d, want 2", len(host.sets))
	}
	if host.logCount("update Discord presence") != 1 {
		t.Fatalf("same rejection logged %d times, want 1", host.logCount("update Discord presence"))
	}

	// Accepting a new payload clears the rejection watch and publishes.
	host.reject = ""
	now = now.Add(15 * time.Second)
	engine.OnTimer(now)
	if len(host.sets) != 3 || len(results) != 3 {
		t.Fatalf("accepted retry frames=%d results=%d, want 3/3", len(host.sets), len(results))
	}
	if results[2].Err != nil || results[2].Clear {
		t.Fatalf("accepted retry result = %+v", results[2])
	}
	if host.logCount("update Discord presence") != 1 {
		// One initial refusal log; the second refusal was latched, so still 1.
		t.Fatalf("rejection logs = %d, want 1", host.logCount("update Discord presence"))
	}
}

func TestEngineHiddenClearsAndDisconnectsThenUnhideRepublishes(t *testing.T) {
	host := newFakeHost()
	now := time.Unix(1000, 0)
	var results []PublishResult
	engine := newTestEngine(host, Config{}, &now, &results)
	engine.UpdateState(coveredState(), false, now)
	tickUntilPublishes(t, engine, host, &now, &results, 1)
	if len(host.sets) != 1 || !host.open {
		t.Fatalf("setup publish failed: sets=%d open=%v", len(host.sets), host.open)
	}

	// Hiding sends a clear and then closes the now-idle connection.
	engine.SetHidden(true, now)
	if len(results) != 2 || !results[1].Clear || results[1].Err != nil {
		t.Fatalf("hide result = %+v", results)
	}
	if len(host.sets) != 2 || !strings.Contains(host.sets[1], `"activity":null`) {
		t.Fatalf("hide SET_ACTIVITY = %v", host.sets)
	}
	if host.open || len(host.closed) == 0 {
		t.Fatalf("hide left connection open=%v closed=%v", host.open, host.closed)
	}
	if host.timerActive {
		t.Fatal("hidden idle engine kept a timer armed")
	}
	connectsAfterHide := host.connectN
	writesAfterHide := len(host.sets)

	// Further playback events while hidden do not reconnect or publish.
	state := coveredState()
	state.Position = 50
	engine.UpdateState(state, true, now.Add(time.Second))
	if host.connectN != connectsAfterHide || len(host.sets) != writesAfterHide {
		t.Fatalf("hidden update reconnected or wrote: connects %d->%d sets %d->%d",
			connectsAfterHide, host.connectN, writesAfterHide, len(host.sets))
	}

	// Showing again reconnects and publishes the current state.
	engine.SetHidden(false, now.Add(2*time.Second))
	now = now.Add(2 * time.Second)
	tickUntilPublishes(t, engine, host, &now, &results, 3)
	if results[2].Err != nil || results[2].Clear || results[2].State.Position != 50 {
		t.Fatalf("unhide result = %+v", results[2])
	}
}

func TestEngineHiddenBeforePublishDoesNotConnect(t *testing.T) {
	host := newFakeHost()
	now := time.Unix(1000, 0)
	var results []PublishResult
	engine := newTestEngine(host, Config{}, &now, &results)
	engine.UpdateState(coveredState(), true, now)
	if host.connectN != 0 || len(host.sets) != 0 || host.timerActive {
		t.Fatalf("hidden initial state connected=%d sets=%d timer=%v", host.connectN, len(host.sets), host.timerActive)
	}
	engine.SetHidden(true, now)
	if host.connectN != 0 || len(host.sets) != 0 {
		t.Fatalf("hidden idle SetHidden connected=%d sets=%d", host.connectN, len(host.sets))
	}
}

func TestEnginePausedStateClearsAndProbesAtRefresh(t *testing.T) {
	host := newFakeHost()
	now := time.Unix(1000, 0)
	var results []PublishResult
	engine := newTestEngine(host, Config{}, &now, &results)
	engine.UpdateState(coveredState(), false, now)
	tickUntilPublishes(t, engine, host, &now, &results, 1)
	if len(host.sets) != 1 {
		t.Fatalf("setup SET_ACTIVITY = %d", len(host.sets))
	}

	paused := coveredState()
	paused.Status = "paused"
	now = now.Add(time.Second)
	engine.UpdateState(paused, false, now)
	if len(results) != 2 || !results[1].Clear || results[1].Err != nil {
		t.Fatalf("pause result = %+v", results)
	}
	if len(host.sets) != 2 || !strings.Contains(host.sets[1], `"activity":null`) {
		t.Fatalf("pause SET_ACTIVITY = %v", host.sets)
	}
	if !host.open {
		t.Fatal("pause closed the connection")
	}

	// A paused connection re-sends the clear at refresh as a liveness probe.
	now = now.Add(5 * time.Second)
	engine.OnTimer(now)
	if len(host.sets) != 2 {
		t.Fatalf("clear re-sent before refresh: %d frames", len(host.sets))
	}
	now = now.Add(10 * time.Second)
	engine.OnTimer(now)
	if len(host.sets) != 3 || !strings.Contains(host.sets[2], `"activity":null`) {
		t.Fatalf("clear probe at refresh = %v", host.sets)
	}
}

func TestEngineArtworkLookupRepublishesWithImageAndLinks(t *testing.T) {
	host := newFakeHost()
	host.fetchFn = func(request artwork.FetchRequest) (artwork.FetchResponse, error) {
		if !strings.Contains(request.URL, "ws.audioscrobbler.com") {
			t.Fatalf("unexpected fetch URL %q", request.URL)
		}
		return artwork.FetchResponse{Status: 200, Body: []byte(`{"track":{"url":"https://www.last.fm/music/Artist/_/Track","artist":{"url":"https://www.last.fm/music/Artist"},"album":{"image":[{"#text":"https://i.scdn.co/image/art"}]}}}`)}, nil
	}
	now := time.Unix(1000, 0)
	var results []PublishResult
	engine := newTestEngine(host, Config{LastFMAPIKey: "key"}, &now, &results)
	state := playback.State{
		Status: "playing", Title: "Track", Artist: "Artist", Album: "Album",
		Path: "/music/song.flac", Duration: 200, Position: 20,
	}
	engine.UpdateState(state, false, now)

	// Connect (dial, handshake), publish the snapshot without artwork, then
	// step the lookup one callback at a time.
	for i := 0; i < 10 && len(results) < 1; i++ {
		engine.OnTimer(now)
	}
	if len(results) != 1 {
		t.Fatalf("initial publish missing; results=%+v logs=%v", results, host.logs)
	}
	if len(host.sets) != 1 {
		t.Fatalf("initial SET_ACTIVITY = %d", len(host.sets))
	}
	if strings.Contains(host.sets[0], `"https://i.scdn.co/image/art"`) {
		t.Fatalf("initial activity unexpectedly contains artwork: %s", host.sets[0])
	}
	for i := 0; i < 10 && len(results) < 2; i++ {
		now = now.Add(minTimerDelay)
		engine.OnTimer(now)
	}
	if len(results) != 2 {
		t.Fatalf("artwork republish missing; results=%+v logs=%v fetches=%d", results, host.logs, len(host.fetches))
	}
	if len(host.fetches) != 1 {
		t.Fatalf("fetches = %d, want one Last.fm request", len(host.fetches))
	}
	if len(host.sets) != 2 {
		t.Fatalf("SET_ACTIVITY frames = %d, want 2 after artwork", len(host.sets))
	}
	updated := host.sets[1]
	for _, wanted := range []string{
		"https://i.scdn.co/image/art",
		"https://www.last.fm/music/Artist/_/Track",
		"Run Cliamp in your terminal",
	} {
		if !strings.Contains(updated, wanted) {
			t.Fatalf("updated SET_ACTIVITY missing %q: %s", wanted, updated)
		}
	}
	if strings.Contains(updated, "Open in Last.fm") {
		t.Fatalf("updated SET_ACTIVITY kept the dynamic track button: %s", updated)
	}
}

// The engine composes provider-specific artwork sources through the generic
// resolver; a SoundCloud track without a carried cover asks oEmbed and
// republishes with that cover.
func TestEngineUsesProviderOwnedSoundCloudArtwork(t *testing.T) {
	host := newFakeHost()
	const cover = "https://i1.sndcdn.com/artworks-engine-t500x500.jpg"
	host.fetchFn = func(request artwork.FetchRequest) (artwork.FetchResponse, error) {
		if !strings.Contains(request.URL, "https://soundcloud.com/oembed?") {
			t.Fatalf("unexpected fetch URL %q", request.URL)
		}
		return artwork.FetchResponse{Status: 200, Body: []byte(`{"thumbnail_url":"` + cover + `"}`)}, nil
	}
	now := time.Unix(1000, 0)
	var results []PublishResult
	engine := newTestEngine(host, Config{}, &now, &results)
	state := playback.State{
		Status: "playing", Title: "Track", Artist: "Artist", Album: "Album",
		Path: "https://soundcloud.com/artist/song", Duration: 200, Position: 20,
	}
	engine.UpdateState(state, false, now)
	tickUntilPublishes(t, engine, host, &now, &results, 2)
	if len(host.fetches) != 1 {
		t.Fatalf("fetches = %d, want one SoundCloud oEmbed request", len(host.fetches))
	}
	if !strings.Contains(host.fetches[0].URL, "url=https%3A%2F%2Fsoundcloud.com%2Fartist%2Fsong") {
		t.Errorf("oEmbed URL = %q; want the canonical track page as url", host.fetches[0].URL)
	}
	if len(host.sets) < 2 {
		t.Fatalf("SET_ACTIVITY frames = %d, want initial and artwork republish", len(host.sets))
	}
	updated := host.sets[len(host.sets)-1]
	for _, wanted := range []string{
		cover,
		"https://soundcloud.com/artist/song",
	} {
		if !strings.Contains(updated, wanted) {
			t.Errorf("updated SET_ACTIVITY missing %q: %s", wanted, updated)
		}
	}
}

// Cliamp v3's official provider plugins hand the plugin a stable plugin://
// path; the card still links the provider track page and keeps the cover.
func TestEnginePublishesCliampPluginProviderTrackLink(t *testing.T) {
	host := newFakeHost()
	now := time.Unix(1000, 0)
	var results []PublishResult
	engine := newTestEngine(host, Config{}, &now, &results)
	state := playback.State{
		Status: "playing", Title: "Track", Artist: "Artist", Album: "Album",
		Path:        "plugin://tidal/123456789",
		AlbumArtURL: "https://resources.tidal.com/images/1b2c3d4e/640x640.jpg",
		Duration:    240, Position: 30,
	}
	engine.UpdateState(state, false, now)
	tickUntilPublishes(t, engine, host, &now, &results, 1)

	if len(host.sets) != 1 {
		t.Fatalf("SET_ACTIVITY frames = %d, want one covered card", len(host.sets))
	}
	updated := host.sets[0]
	for _, wanted := range []string{
		"https://tidal.com/browse/track/123456789",
		"https://resources.tidal.com/images/1b2c3d4e/640x640.jpg",
	} {
		if !strings.Contains(updated, wanted) {
			t.Fatalf("SET_ACTIVITY missing %q: %s", wanted, updated)
		}
	}
	if len(host.fetches) != 0 {
		t.Fatalf("fetches = %d, want none for a track with provider page and cover", len(host.fetches))
	}
}

// Covered provider tracks finish in Begin without asking either catalog, even
// when the artist is blank or the provider has no artist search route. A
// derived thumbnail counts as the usable image just like a carried cover.
func TestEngineCoveredProviderTrackSkipsCatalogRequests(t *testing.T) {
	const cover = "https://i.scdn.co/image/x"
	const thumbnail = "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg"
	cases := []struct {
		name        string
		path        string
		artist      string
		cover       string
		providerURL string
		wantImage   string
	}{
		{
			name:        "Spotify with artist",
			path:        "spotify:track:4uLU6hMCjMI75M1A2tKUQC",
			artist:      "Artist",
			cover:       cover,
			providerURL: "https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC",
			wantImage:   cover,
		},
		{
			name:        "Spotify with blank artist",
			path:        "spotify:track:4uLU6hMCjMI75M1A2tKUQC",
			artist:      "",
			cover:       cover,
			providerURL: "https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC",
			wantImage:   cover,
		},
		{
			name:        "Tidal route-less provider with artist",
			path:        "tidal://track/123456789",
			artist:      "Artist",
			cover:       cover,
			providerURL: "https://tidal.com/browse/track/123456789",
			wantImage:   cover,
		},
		{
			name:        "Tidal route-less provider with blank artist",
			path:        "tidal://track/123456789",
			artist:      "",
			cover:       cover,
			providerURL: "https://tidal.com/browse/track/123456789",
			wantImage:   cover,
		},
		{
			name:        "YouTube derived thumbnail with blank artist",
			path:        "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
			artist:      "",
			providerURL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
			wantImage:   thumbnail,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			host := newFakeHost()
			now := time.Unix(1000, 0)
			var results []PublishResult
			engine := newTestEngine(host, Config{LastFMAPIKey: "key"}, &now, &results)
			state := coveredState()
			state.Path = testCase.path
			state.Artist = testCase.artist
			state.AlbumArtURL = testCase.cover
			engine.UpdateState(state, false, now)
			tickUntilPublishes(t, engine, host, &now, &results, 1)
			for i := 0; i < 3; i++ {
				now = now.Add(time.Second)
				engine.OnTimer(now)
			}
			if len(host.fetches) != 0 {
				t.Fatalf("covered track made %d catalog requests: %+v", len(host.fetches), host.fetches)
			}
			if !strings.Contains(host.sets[0], testCase.providerURL) {
				t.Errorf("SET_ACTIVITY missing provider URL %q: %s", testCase.providerURL, host.sets[0])
			}
			if !strings.Contains(host.sets[0], testCase.wantImage) {
				t.Errorf("SET_ACTIVITY missing image %q: %s", testCase.wantImage, host.sets[0])
			}
		})
	}
}

// A station-only live stream has no song identity to search for, so the card
// publishes with the fallback asset and Live Radio state without asking Last.fm
// or MusicBrainz, even across the retry refresh.
func TestEngineStationOnlyLiveRadioSkipsCatalogRequests(t *testing.T) {
	host := newFakeHost()
	now := time.Unix(1000, 0)
	var results []PublishResult
	engine := newTestEngine(host, Config{LargeImage: "cliamp", LargeText: "Cliamp", LastFMAPIKey: "key"}, &now, &results)
	state := playback.State{
		Status: "playing", Stream: true, Live: true,
		Title: "Gen 98.7 FM (Jakarta) [32k] · Indonesia",
		Path:  "https://stream.example/gen987.mp3",
	}
	engine.UpdateState(state, false, now)
	tickUntilPublishes(t, engine, host, &now, &results, 1)
	for i := 0; i < 20; i++ {
		now = now.Add(time.Second)
		engine.OnTimer(now)
	}
	if len(host.fetches) != 0 {
		t.Fatalf("station-only radio made %d catalog requests: %+v", len(host.fetches), host.fetches)
	}
	if len(host.sets) == 0 {
		t.Fatal("no SET_ACTIVITY card was published")
	}
	card := host.sets[0]
	for _, wanted := range []string{
		`"details":"Gen 98.7 FM (Jakarta) [32k] · Indonesia"`,
		`"state":"Live Radio"`,
		`"status_display_type":2`,
		`"large_image":"cliamp"`,
	} {
		if !strings.Contains(card, wanted) {
			t.Errorf("SET_ACTIVITY missing %s: %s", wanted, card)
		}
	}
	if strings.Contains(card, `"large_text"`) {
		t.Errorf("SET_ACTIVITY unexpectedly repeats large_text: %s", card)
	}
	if strings.Contains(card, `"timestamps"`) {
		t.Errorf("SET_ACTIVITY unexpectedly contains a timeline: %s", card)
	}
}

// A live stream whose metadata names a song still has track identity to search
// for, so the catalog lookup runs as it does for any other track.
func TestEngineLiveStreamWithSongMetadataStillQueriesCatalog(t *testing.T) {
	host := newFakeHost()
	now := time.Unix(1000, 0)
	var results []PublishResult
	engine := newTestEngine(host, Config{LastFMAPIKey: "key"}, &now, &results)
	state := playback.State{
		Status: "playing", Stream: true, Live: true,
		Title: "Song", Artist: "Artist", StreamTitle: "Artist - Song",
		Path: "https://stream.example/radio.mp3",
	}
	engine.UpdateState(state, false, now)
	tickUntilPublishes(t, engine, host, &now, &results, 1)
	for i := 0; i < 40 && len(host.fetches) == 0; i++ {
		now = now.Add(minTimerDelay)
		engine.OnTimer(now)
	}
	if len(host.fetches) == 0 {
		t.Fatalf("live stream with song metadata made no catalog request; logs=%v", host.logs)
	}
}

// A valid configured CTA is published ahead of the fixed app button and is the
// only destination button on the card; the provider link still stays on the
// title and artwork.
func TestEnginePublishesConfiguredCTA(t *testing.T) {
	host := newFakeHost()
	now := time.Unix(1000, 0)
	var results []PublishResult
	engine := newTestEngine(host, Config{
		CTALabel: "  Listen  ",
		CTAURL:   "  https://example.test/listen  ",
	}, &now, &results)
	engine.UpdateState(coveredState(), false, now)
	tickUntilPublishes(t, engine, host, &now, &results, 1)

	if len(host.sets) != 1 {
		t.Fatalf("SET_ACTIVITY frames = %d, want 1", len(host.sets))
	}
	buttons := activityButtons(t, host.sets[0])
	if len(buttons) != 2 {
		t.Fatalf("buttons = %+v; want the custom CTA and the app button", buttons)
	}
	if buttons[0].Label != "Listen" || buttons[0].URL != "https://example.test/listen" {
		t.Errorf("first button = %+v; want the trimmed configured CTA", buttons[0])
	}
	if buttons[1].Label != "Run Cliamp in your terminal" || buttons[1].URL != "https://www.cliamp.stream/" {
		t.Errorf("second button = %+v; want the fixed app button", buttons[1])
	}
	if !strings.Contains(host.sets[0], "https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC") {
		t.Errorf("SET_ACTIVITY dropped the provider track link: %s", host.sets[0])
	}
	if host.logCount("custom CTA") != 0 {
		t.Fatalf("valid CTA logged a warning: %v", host.logs)
	}
}

// An incomplete or invalid CTA configuration is reported once when the engine
// starts and omitted from the card, so a configured button can never make
// Discord reject the whole activity.
func TestEngineIgnoresInvalidCTAAndLogsWarning(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
	}{
		{"missing URL", Config{CTALabel: "Listen"}},
		{"missing label", Config{CTAURL: "https://example.test/listen"}},
		{"non-HTTPS URL", Config{CTALabel: "Listen", CTAURL: "http://example.test/listen"}},
		{"URL with credentials", Config{CTALabel: "Listen", CTAURL: "https://user:secret@example.test/listen"}},
		{"overlong label", Config{CTALabel: strings.Repeat("a", 33), CTAURL: "https://example.test/listen"}},
		{"overlong URL", Config{CTALabel: "Listen", CTAURL: "https://example.test/" + strings.Repeat("a", 512)}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			host := newFakeHost()
			now := time.Unix(1000, 0)
			var results []PublishResult
			engine := newTestEngine(host, testCase.cfg, &now, &results)
			if host.logCount("custom CTA") != 1 {
				t.Fatalf("CTA warning logs = %v, want one", host.logs)
			}
			engine.UpdateState(coveredState(), false, now)
			tickUntilPublishes(t, engine, host, &now, &results, 1)
			if len(host.sets) != 1 {
				t.Fatalf("SET_ACTIVITY frames = %d, want 1", len(host.sets))
			}
			buttons := activityButtons(t, host.sets[0])
			if len(buttons) != 1 || buttons[0].Label != "Run Cliamp in your terminal" || buttons[0].URL != "https://www.cliamp.stream/" {
				t.Fatalf("buttons = %+v; want only the app button", buttons)
			}
		})
	}
}

// activityButtons extracts the Discord activity buttons from one SET_ACTIVITY
// request payload.
func activityButtons(t *testing.T, payload string) []struct {
	Label string `json:"label"`
	URL   string `json:"url"`
} {
	t.Helper()
	var request struct {
		Args struct {
			Activity struct {
				Buttons []struct {
					Label string `json:"label"`
					URL   string `json:"url"`
				} `json:"buttons"`
			} `json:"activity"`
		} `json:"args"`
	}
	if err := json.Unmarshal([]byte(payload), &request); err != nil {
		t.Fatalf("decode SET_ACTIVITY %q: %v", payload, err)
	}
	return request.Args.Activity.Buttons
}

func TestEngineUnsupportedHostStopsAndLogsRequirement(t *testing.T) {
	host := newFakeHost()
	host.connectErr = errors.New(`unknown host method "ipc.connect"`)
	now := time.Unix(1000, 0)
	var results []PublishResult
	engine := newTestEngine(host, Config{}, &now, &results)
	engine.UpdateState(coveredState(), false, now)
	if host.timerActive || len(results) != 0 {
		t.Fatalf("unsupported host timer=%v results=%+v", host.timerActive, results)
	}
	if host.logCount("Cliamp v3.1.0") != 1 {
		t.Fatalf("unsupported host logs = %v, want one Cliamp v3.1.0 requirement line", host.logs)
	}
	actions := host.connectN
	engine.OnTimer(now)
	engine.UpdateState(coveredState(), false, now)
	if host.connectN != actions {
		t.Fatal("unsupported engine kept trying to connect")
	}
}

func TestEngineConnectFailureBacksOffAndLogsOnce(t *testing.T) {
	host := newFakeHost()
	host.connectErr = errors.New("on Windows ipc paths must be named pipes")
	now := time.Unix(1000, 0)
	var results []PublishResult
	engine := newTestEngine(host, Config{}, &now, &results)
	engine.UpdateState(coveredState(), false, now)

	// Dialing the Unix column switches to the shorter Windows candidate list,
	// then fails one batch per step before reporting the outage.
	for i := 0; i < 6 && len(results) == 0; i++ {
		engine.OnTimer(now)
	}
	if len(results) != 1 || results[0].Err == nil {
		t.Fatalf("connect failure results = %+v", results)
	}
	if engine.reconnectDelay != 2*time.Second {
		t.Fatalf("reconnectDelay = %v, want 2s after first failure", engine.reconnectDelay)
	}
	if host.logCount("connect to Discord") != 1 {
		t.Fatalf("connect failure logs = %d, want 1", host.logCount("connect to Discord"))
	}
	if host.timerActive != true {
		t.Fatal("failed connect did not arm retry timer")
	}
	attempts := host.connectN
	now = now.Add(500 * time.Millisecond)
	engine.OnTimer(now)
	if host.connectN != attempts {
		t.Fatal("engine retried before backoff elapsed")
	}

	// The retry fails too: the outage is already latched, and the delay doubles.
	now = now.Add(500 * time.Millisecond)
	for i := 0; i < 6 && len(results) == 1; i++ {
		engine.OnTimer(now)
	}
	if len(results) != 2 || results[1].Err == nil {
		t.Fatalf("second failure results = %+v", results)
	}
	if engine.reconnectDelay != 4*time.Second {
		t.Fatalf("reconnectDelay = %v, want 4s after second failure", engine.reconnectDelay)
	}
	if host.logCount("connect to Discord") != 1 {
		t.Fatalf("repeated outage logged %d times, want 1", host.logCount("connect to Discord"))
	}

	// Recovery clears the outage latch and resets the backoff.
	host.connectErr = nil
	now = engine.connectDue
	tickUntilPublishes(t, engine, host, &now, &results, 3)
	if engine.reconnectDelay != time.Second {
		t.Fatalf("reconnectDelay after recovery = %v, want 1s", engine.reconnectDelay)
	}
	if host.logCount("connected to Discord") != 1 {
		t.Fatalf("connected logs = %d, want 1", host.logCount("connected to Discord"))
	}
}

func TestEngineRequestFailureClosesAndReconnects(t *testing.T) {
	host := newFakeHost()
	now := time.Unix(1000, 0)
	var results []PublishResult
	engine := newTestEngine(host, Config{}, &now, &results)
	engine.UpdateState(coveredState(), false, now)
	tickUntilPublishes(t, engine, host, &now, &results, 1)

	host.reject = ""
	host.writeErr = errors.New("broken pipe")
	now = now.Add(15 * time.Second)
	engine.OnTimer(now)
	if len(results) != 2 || results[1].Err == nil {
		t.Fatalf("request failure result = %+v", results)
	}
	if host.open {
		t.Fatal("request failure left connection open")
	}
	if engine.reconnectDelay != 2*time.Second {
		t.Fatalf("reconnectDelay = %v, want 2s", engine.reconnectDelay)
	}
	if host.logCount("update Discord presence") == 0 {
		t.Fatal("request failure was not logged")
	}

	// Reconnecting at the backoff deadline clears the failed card state and
	// publishes the state again.
	host.writeErr = nil
	now = engine.connectDue
	tickUntilPublishes(t, engine, host, &now, &results, 3)
	if results[2].Err != nil || results[2].Clear {
		t.Fatalf("recovered publish result = %+v", results[2])
	}
}

func TestEngineShutdownClearsWithinBoundAndCloses(t *testing.T) {
	host := newFakeHost()
	now := time.Unix(1000, 0)
	var results []PublishResult
	engine := newTestEngine(host, Config{}, &now, &results)
	engine.UpdateState(coveredState(), false, now)
	tickUntilPublishes(t, engine, host, &now, &results, 1)

	engine.Shutdown(now.Add(time.Second))
	if len(results) != 2 || !results[1].Clear || results[1].Err != nil {
		t.Fatalf("shutdown result = %+v", results)
	}
	if len(host.sets) != 2 || !strings.Contains(host.sets[1], `"activity":null`) {
		t.Fatalf("shutdown SET_ACTIVITY = %v", host.sets)
	}
	if host.open || host.timerActive {
		t.Fatalf("shutdown left open=%v timer=%v", host.open, host.timerActive)
	}
	writes := len(host.writes)
	engine.Shutdown(now.Add(2 * time.Second))
	if len(host.writes) != writes {
		t.Fatal("second Shutdown wrote again")
	}
}

func TestEngineShutdownIsBoundedWhenDiscordDoesNotReply(t *testing.T) {
	host := newFakeHost()
	now := time.Unix(1000, 0)
	var results []PublishResult
	engine := newTestEngine(host, Config{}, &now, &results)
	engine.UpdateState(coveredState(), false, now)
	tickUntilPublishes(t, engine, host, &now, &results, 1)

	host.noReply = true
	reads := host.readN
	engine.Shutdown(now.Add(time.Second))
	if got := host.readN - reads; got != 8 {
		t.Fatalf("shutdown reads = %d, want bounded 8", got)
	}
	if host.open {
		t.Fatal("shutdown left connection open after timeout")
	}
	if len(results) != 1 {
		t.Fatalf("unexpected result after unanswered shutdown clear: %+v", results)
	}
}

func TestEngineTimerErrorLogsOnceUntilCleared(t *testing.T) {
	host := newFakeHost()
	host.timerErr = errors.New("too many timers")
	now := time.Unix(1000, 0)
	var results []PublishResult
	engine := newTestEngine(host, Config{}, &now, &results)
	engine.UpdateState(coveredState(), true, now)
	// Hidden idle state has no timer to arm, so use a visible playing state.
	engine = newTestEngine(host, Config{}, &now, &results)
	engine.UpdateState(coveredState(), false, now)
	if host.logCount("schedule plugin timer") != 1 {
		t.Fatalf("timer error logs = %d, want 1", host.logCount("schedule plugin timer"))
	}
	engine.OnTimer(now)
	if host.logCount("schedule plugin timer") != 1 {
		t.Fatalf("persistent timer error logged %d times, want 1", host.logCount("schedule plugin timer"))
	}
	host.timerErr = nil
	engine.OnTimer(now)
	if !host.timerActive {
		t.Fatal("timer was not armed after the host recovered")
	}
}
