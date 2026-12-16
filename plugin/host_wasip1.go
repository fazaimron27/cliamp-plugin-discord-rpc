//go:build wasip1

package main

// This file adapts Cliamp's host services to the daemonless engine: raw local
// IPC bytes, HTTP artwork fetches, logging, and the single timer.

import (
	"context"
	"strings"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/artwork"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/engine"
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
