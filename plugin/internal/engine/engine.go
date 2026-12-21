// Package engine drives Discord Rich Presence inside the Wasm plugin.
//
// The guest has one serialized callback budget, so every piece of work here is
// incremental: one host IPC step or one HTTP fetch per callback, with the host
// timer scheduling the next tick. The engine owns the playback state, artwork
// lookup, Discord connection lifecycle, and presence publishing; Cliamp only
// carries the raw IPC bytes and HTTP requests.
package engine

// This file holds the public shape of the engine: its configuration, the host
// surface it drives, and its lifecycle entry points.

import (
	"context"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/artwork"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/discord"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/presence"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/provider"
	providerartwork "github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/provider/artwork"
)

// TimerID is the single host timer the engine keeps armed for its next step.
const TimerID = "discord-rpc"

const (
	defaultRefresh   = 15 * time.Second
	minTimerDelay    = 10 * time.Millisecond
	dialRetryInitial = time.Second
	dialRetryMax     = 15 * time.Second
)

// Config is the plugin config read from Cliamp.
type Config struct {
	ApplicationID string
	LastFMAPIKey  string
	LargeImage    string
	LargeText     string
	CTALabel      string
	CTAURL        string
}

// Host is the host surface the engine uses: raw Discord IPC bytes, HTTP
// fetching for artwork, one log writer, and the timer service.
type Host interface {
	discord.Host
	Fetch(ctx context.Context, request artwork.FetchRequest) (artwork.FetchResponse, error)
	Log(level, message string)
	TimerAfter(id string, delay time.Duration) error
	TimerCancel(id string) error
}

// PublishResult reports one asynchronous publish outcome to the plugin entry
// point, which folds it into diagnostics and announces a visible activity.
type PublishResult struct {
	Err       error
	Clear     bool
	State     playback.State
	HaveState bool
}

// Callbacks reports async outcomes back to the plugin entry point.
type Callbacks struct {
	OnPublish func(PublishResult)
}

// Engine is the incremental presence state machine.
type Engine struct {
	cfg       Config
	cta       presence.Button
	refresh   time.Duration
	host      Host
	resolver  artwork.Resolver
	client    *discord.Client
	callbacks Callbacks
	now       func() time.Time

	state     playback.State
	target    provider.Target
	haveState bool
	hidden    bool
	tracker   timelineTracker

	artworkTrack   string
	artworkInfo    artwork.TrackInfo
	lookup         *artwork.Lookup
	lookupActive   bool
	lookupNext     time.Time
	artworkRetryAt time.Time
	artworkFailure latch

	publishedKey    string
	publishedAt     time.Time
	activeKey       string
	activeClear     bool
	activeState     playback.State
	activeHaveState bool
	rejectedKey     string
	rejectedAt      time.Time

	triedDiscord   bool
	connectDue     time.Time
	reconnectDelay time.Duration
	unreachable    latch
	rejections     rejectionWatch

	unsupported bool
	quitting    bool
	timerSet    bool
	timerErr    latch
}

// New constructs an engine for one plugin instance. now is injectable so tests
// can drive timers without waiting.
func New(cfg Config, host Host, callbacks Callbacks, now func() time.Time) *Engine {
	if now == nil {
		now = time.Now
	}
	refresh := defaultRefresh
	cta, err := presence.NewCTA(cfg.CTALabel, cfg.CTAURL)
	if err != nil {
		host.Log("warn", "discord-rpc: custom CTA ignored: "+err.Error())
	}
	e := &Engine{
		cfg:            cfg,
		cta:            cta,
		refresh:        refresh,
		host:           host,
		callbacks:      callbacks,
		now:            now,
		reconnectDelay: dialRetryInitial,
	}
	e.resolver = artwork.Resolver{
		LastFM:          artwork.NewLastFM(cfg.LastFMAPIKey, artwork.WithLastFMFetcher(host), artwork.WithLastFMClock(now)),
		ProviderSources: providerartwork.DefaultSources(host, now),
		MusicBrainz: artwork.NewMusicBrainz(
			artwork.WithMusicBrainzFetcher(host),
			artwork.WithMusicBrainzClock(now),
			artwork.WithMusicBrainzSingleAttempt(),
		),
	}
	e.client = discord.NewClient(cfg.ApplicationID, host)
	e.tracker = timelineTracker{nowUnix: func() int64 { return now().Unix() }}
	return e
}

// UpdateState accepts one playback state and schedules the next step. Hidden
// suppresses connection and publishing while still letting the engine clear a
// card that was already shown.
func (e *Engine) UpdateState(state playback.State, hidden bool, now time.Time) {
	if e.quitting || e.unsupported {
		return
	}
	e.applyHidden(hidden)
	state = e.tracker.Accept(state)
	e.state = state
	e.target = provider.Resolve(state.Path)
	e.haveState = true
	if !hidden && state.IsPlaying() {
		e.triedDiscord = true
	}
	e.Tick(now)
}

// SetHidden flips the stored presence flag for an engine that already has
// state, clearing the card when hidden.
func (e *Engine) SetHidden(hidden bool, now time.Time) {
	if e.quitting || e.unsupported {
		return
	}
	e.applyHidden(hidden)
	if !hidden && e.haveState && e.state.IsPlaying() {
		e.triedDiscord = true
	}
	e.Tick(now)
}

// applyHidden records the hidden flag and closes an idle connection when there
// is no card to clear. A card that is already shown keeps its connection long
// enough for Tick to clear it.
func (e *Engine) applyHidden(hidden bool) {
	e.hidden = hidden
	if !hidden {
		return
	}
	if !e.hasPublishedCard() && !e.client.Busy() {
		_ = e.client.Close()
		e.connectDue = time.Time{}
		e.activeKey = ""
		e.activeClear = false
		e.activeState = playback.State{}
		e.activeHaveState = false
		e.cancelTimer()
	}
}

func (e *Engine) hasPublishedCard() bool {
	return e.publishedKey != "" && e.publishedKey != "clear"
}

// OnTimer is called when the host delivers the engine timer.
func (e *Engine) OnTimer(now time.Time) {
	if e.quitting || e.unsupported {
		return
	}
	e.Tick(now)
}

// Tick advances at most one blocking host operation and arms the next timer.
func (e *Engine) Tick(now time.Time) {
	if e.quitting || e.unsupported {
		return
	}
	if e.client.Busy() {
		result := e.client.PumpRequest(now)
		e.handleRequest(now, result)
		e.arm(now)
		return
	}
	e.ensureArtwork(now)
	if e.client.Connected() && e.needsSend(now) {
		key, activity := e.currentDesired(now)
		if err := e.client.BeginSet(now, activity); err != nil {
			e.failConnection(now, err, PublishResult{
				Clear:     key == "clear",
				State:     e.state,
				HaveState: e.haveState,
			})
		} else {
			e.activeKey = key
			e.activeClear = key == "clear"
			e.activeState = e.state
			e.activeHaveState = e.haveState
			result := e.client.PumpRequest(now)
			e.handleRequest(now, result)
		}
		e.arm(now)
		return
	}
	if !e.client.Connected() && e.shouldConnect() {
		if e.connectDue.IsZero() || !now.Before(e.connectDue) {
			result := e.client.ConnectStep(now)
			e.handleConnect(now, result)
			e.arm(now)
			return
		}
	}
	if e.visiblePlaying() && e.lookupActive && (e.lookupNext.IsZero() || !now.Before(e.lookupNext)) {
		e.stepLookup(now)
		e.arm(now)
		return
	}
	e.arm(now)
}

// Shutdown clears the Discord card and closes the connection. It performs a
// bounded best-effort clear because the app.quit callback has to return.
func (e *Engine) Shutdown(now time.Time) {
	if e.quitting {
		return
	}
	e.quitting = true
	e.cancelTimer()
	if e.client.Connected() {
		if e.client.Busy() {
			e.client.AbandonActive()
		}
		if err := e.client.BeginSet(now, nil); err == nil {
			e.activeKey = "clear"
			e.activeClear = true
			e.activeState = e.state
			e.activeHaveState = e.haveState
			result := discord.RequestResult{Kind: discord.RequestWorking}
			for attempt := 0; attempt < 8; attempt++ {
				result = e.client.PumpRequest(e.now())
				if result.Kind != discord.RequestWorking {
					break
				}
			}
			clear := e.clearActive()
			switch result.Kind {
			case discord.RequestDone:
				e.call(PublishResult{Clear: true, State: clear.State, HaveState: clear.HaveState})
			case discord.RequestRejected, discord.RequestFailed:
				clear.Err = result.Err
				e.call(clear)
			}
		}
	}
	_ = e.client.Close()
	e.publishedKey = ""
	e.activeKey = ""
	e.activeClear = false
	e.activeState = playback.State{}
	e.activeHaveState = false
}

func (e *Engine) call(result PublishResult) {
	if e.callbacks.OnPublish != nil {
		e.callbacks.OnPublish(result)
	}
}

func (e *Engine) clearActive() PublishResult {
	result := PublishResult{
		Clear:     e.activeClear,
		State:     e.activeState,
		HaveState: e.activeHaveState,
	}
	e.activeKey = ""
	e.activeClear = false
	e.activeState = playback.State{}
	e.activeHaveState = false
	return result
}

func (e *Engine) currentDesired(now time.Time) (string, *presence.Activity) {
	if !e.haveState {
		return "", nil
	}
	if e.hidden || !e.state.IsPlaying() {
		return "clear", nil
	}
	links := linksFor(e.state, e.target, e.artworkInfo)
	key := republishKey(e.state, e.artworkInfo, links)
	activity := presence.Build(
		e.state,
		presence.Options{LargeImage: e.cfg.LargeImage, LargeText: e.cfg.LargeText, CTA: e.cta},
		e.artworkInfo.Image,
		links,
		now,
	)
	return key, activity
}

func (e *Engine) visiblePlaying() bool {
	return e.haveState && !e.hidden && e.state.IsPlaying()
}

func (e *Engine) needsSend(now time.Time) bool {
	if !e.client.Connected() {
		return false
	}
	key, _ := e.currentDesired(now)
	if key == "" {
		return false
	}
	if e.rejectedKey == key && now.Before(e.rejectedAt.Add(e.refresh)) {
		return false
	}
	if key == "clear" {
		if e.publishedKey != "clear" {
			return true
		}
		if e.hidden {
			return false
		}
		return e.publishedAt.IsZero() || now.Sub(e.publishedAt) >= e.refresh
	}
	if key != e.publishedKey {
		return true
	}
	return e.publishedAt.IsZero() || now.Sub(e.publishedAt) >= e.refresh
}

func (e *Engine) arm(now time.Time) {
	if e.quitting || e.unsupported {
		e.cancelTimer()
		return
	}
	var next time.Time
	consider := func(deadline time.Time) {
		if deadline.IsZero() {
			return
		}
		if next.IsZero() || deadline.Before(next) {
			next = deadline
		}
	}

	if e.client.Busy() {
		consider(now)
	}
	if e.client.State() == discord.StateHandshaking && e.shouldConnect() {
		consider(now)
	}
	if !e.client.Connected() && e.client.State() != discord.StateHandshaking && e.shouldConnect() {
		if e.connectDue.IsZero() || !now.Before(e.connectDue) {
			consider(now)
		} else {
			consider(e.connectDue)
		}
	}
	if e.client.Connected() {
		if e.needsSend(now) {
			consider(now)
		} else if !e.hidden {
			key, _ := e.currentDesired(now)
			if key != "" {
				due := time.Time{}
				if !e.publishedAt.IsZero() {
					due = e.publishedAt.Add(e.refresh)
				}
				if e.rejectedKey != "" && e.rejectedKey == key {
					rejectedDue := e.rejectedAt.Add(e.refresh)
					if due.IsZero() || rejectedDue.After(due) {
						due = rejectedDue
					}
				}
				if !due.IsZero() {
					if !now.Before(due) {
						consider(now)
					} else {
						consider(due)
					}
				}
			}
		}
	}
	if e.visiblePlaying() && e.lookupActive {
		if e.lookupNext.IsZero() || !now.Before(e.lookupNext) {
			consider(now)
		} else {
			consider(e.lookupNext)
		}
	}
	if e.visiblePlaying() && !e.lookupActive &&
		e.artworkInfo.Image == "" && !e.artworkRetryAt.IsZero() {
		if !now.Before(e.artworkRetryAt) {
			consider(now)
		} else {
			consider(e.artworkRetryAt)
		}
	}
	if next.IsZero() {
		e.cancelTimer()
		return
	}
	delay := next.Sub(now)
	if delay < minTimerDelay {
		delay = minTimerDelay
	}
	if err := e.host.TimerAfter(TimerID, delay); err != nil {
		if e.timerErr.first(err.Error()) {
			e.host.Log("error", "schedule plugin timer: "+err.Error())
		}
		return
	}
	e.timerErr.clear()
	e.timerSet = true
}

func (e *Engine) cancelTimer() {
	if !e.timerSet {
		return
	}
	_ = e.host.TimerCancel(TimerID)
	e.timerSet = false
}
