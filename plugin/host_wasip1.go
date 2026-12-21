package main

// This file adapts Cliamp's host services to the plugin's interfaces: raw local
// IPC bytes, HTTP artwork fetches, logging, timers, live state reads,
// diagnostics storage, the presence store, and engine configuration.

import (
	"context"
	"strings"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/artwork"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/diagnostics"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/engine"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
	cliamp "github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/sdk"
)

const (
	defaultApplicationID = "1537329890829926400"
	defaultLargeImage    = "cliamp"
	defaultLargeText     = "Cliamp"
)

type wasmHost struct{}

func (wasmHost) Connect(path string, timeoutMS int) (int64, int, error) {
	var result struct {
		ID  int64 `json:"id"`
		PID int   `json:"pid"`
	}
	err := cliamp.Call("ipc.connect", map[string]any{
		"path":       path,
		"timeout_ms": timeoutMS,
	}, &result)
	return result.ID, result.PID, err
}

func (wasmHost) Read(id int64, maxBytes, timeoutMS int) ([]byte, bool, error) {
	var result struct {
		Data []byte `json:"data"`
		EOF  bool   `json:"eof"`
	}
	err := cliamp.Call("ipc.read", map[string]any{
		"id":         id,
		"max_bytes":  maxBytes,
		"timeout_ms": timeoutMS,
	}, &result)
	return result.Data, result.EOF, err
}

func (wasmHost) Write(id int64, data []byte, timeoutMS int) error {
	return cliamp.Call("ipc.write", map[string]any{
		"id":         id,
		"data":       data,
		"timeout_ms": timeoutMS,
	}, nil)
}

func (wasmHost) Close(id int64) error {
	return cliamp.Call("ipc.close", map[string]any{"id": id}, nil)
}

func (wasmHost) Fetch(ctx context.Context, request artwork.FetchRequest) (artwork.FetchResponse, error) {
	_ = ctx
	params := map[string]any{
		"method": request.Method,
		"url":    request.URL,
		"binary": true,
	}
	if len(request.Headers) > 0 {
		params["headers"] = request.Headers
	}
	var result struct {
		Status  int                 `json:"status"`
		Headers map[string][]string `json:"headers"`
		Body    []byte              `json:"body"`
	}
	if err := cliamp.Call("http.request", params, &result); err != nil {
		return artwork.FetchResponse{}, err
	}
	return artwork.FetchResponse{
		Status: result.Status,
		Body:   result.Body,
		Header: result.Headers,
	}, nil
}

func (wasmHost) Log(level, message string) {
	_ = cliamp.Call("log", map[string]string{
		"level":   level,
		"message": message,
	}, nil)
}

func (wasmHost) TimerAfter(id string, delay time.Duration) error {
	return cliamp.Call("timer.after", map[string]any{
		"id":      id,
		"seconds": delay.Seconds(),
	}, nil)
}

func (wasmHost) TimerCancel(id string) error {
	return cliamp.Call("timer.cancel", map[string]string{"id": id}, nil)
}

func loadEngineConfig() engine.Config {
	raw := map[string]string{}
	_ = cliamp.Call("config", nil, &raw)
	cfg := engine.Config{
		ApplicationID: strings.TrimSpace(raw["app_id"]),
		LastFMAPIKey:  strings.TrimSpace(raw["lastfm_api_key"]),
		LargeImage:    strings.TrimSpace(raw["large_image"]),
		LargeText:     strings.TrimSpace(raw["large_text"]),
		CTALabel:      strings.TrimSpace(raw["cta_label"]),
		CTAURL:        strings.TrimSpace(raw["cta_url"]),
	}
	if cfg.ApplicationID == "" {
		cfg.ApplicationID = defaultApplicationID
	}
	if cfg.LargeImage == "" {
		cfg.LargeImage = defaultLargeImage
	}
	if cfg.LargeText == "" {
		cfg.LargeText = defaultLargeText
	}
	return cfg
}

// wasmSource reads the player and track once per event and shares the answer
// among the fields that fall back to it.
type wasmSource struct {
	player *playerState
	track  *trackState
}

// Player returns the live player state, reading it on first use.
func (s *wasmSource) Player() (playerState, error) {
	if s.player != nil {
		return *s.player, nil
	}
	var value playerState
	if err := cliamp.Call("player.get", nil, &value); err != nil {
		return playerState{}, err
	}
	s.player = &value
	return value, nil
}

// Track returns the live track, reading it on first use.
func (s *wasmSource) Track() (trackState, error) {
	if s.track != nil {
		return *s.track, nil
	}
	var value trackState
	if err := cliamp.Call("track.get", nil, &value); err != nil {
		return trackState{}, err
	}
	s.track = &value
	return value, nil
}

// wasmDiagnosticsHost is the diagnostics host the running plugin uses. Every
// call is a host service, so the record survives a reload and the commands read
// the same configuration the engine does.
type wasmDiagnosticsHost struct{}

// Now returns the host clock in Unix milliseconds.
func (wasmDiagnosticsHost) Now() (int64, error) {
	var ms int64
	err := cliamp.Call("time", nil, &ms)
	return ms, err
}

// Status returns the player status without building playback state, so a
// withheld publish can still record what the player was doing.
func (wasmDiagnosticsHost) Status() (string, error) {
	var player playerState
	if err := cliamp.Call("player.get", nil, &player); err != nil {
		return "", err
	}
	return player.Status, nil
}

// Playback builds the playback state an event-less command reading would use,
// which is what makes the publishable line current rather than historical.
func (wasmDiagnosticsHost) Playback() (playback.State, bool, error) {
	return buildState(playbackEvent{}, &wasmSource{})
}

// Load reads the durable record. A missing key arrives as a JSON null, which
// leaves the zero record in place.
func (wasmDiagnosticsHost) Load() (diagnostics.Record, error) {
	var record diagnostics.Record
	if err := cliamp.Call("store.get", map[string]string{"key": diagnostics.StoreKey}, &record); err != nil {
		return diagnostics.Record{}, err
	}
	return record, nil
}

// Save replaces the durable record.
func (wasmDiagnosticsHost) Save(record diagnostics.Record) error {
	return cliamp.Call("store.set", map[string]any{
		"key":   diagnostics.StoreKey,
		"value": record,
	}, nil)
}

// wasmPresenceHost is the presenceHost the running plugin uses: the stored flag
// plus the two engine actions the key can request.
type wasmPresenceHost struct{}

// Hidden reads the stored flag. A missing key arrives as JSON null and leaves
// the flag false, which is the visible default.
func (wasmPresenceHost) Hidden() (bool, error) {
	var hidden bool
	err := cliamp.Call("store.get", map[string]string{"key": presenceKey}, &hidden)
	return hidden, err
}

// SetHidden replaces the stored flag.
func (wasmPresenceHost) SetHidden(hidden bool) error {
	return cliamp.Call("store.set", map[string]any{
		"key":   presenceKey,
		"value": hidden,
	}, nil)
}

// PublishLive publishes the state an ordinary event would send now.
func (wasmPresenceHost) PublishLive() error {
	return handleShowPresence()
}

// PublishStopped clears the card through the engine.
func (wasmPresenceHost) PublishStopped() error {
	return handleHidePresence()
}

// logError writes one error line to the plugin log and returns the logging
// failure, if any, so a broken log does not disappear.
func logError(message string) error {
	return cliamp.Call("log", map[string]string{
		"level":   "error",
		"message": message,
	}, nil)
}
