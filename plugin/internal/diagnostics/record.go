// Package diagnostics records publish outcomes and renders the plugin's status
// and check commands and diagnostics screen.
package diagnostics

// This file owns the durable identity-free record: its shape, the host
// surface, the write throttle, and the record update rule. The record holds no
// track title, path, or credential because it survives on disk and is printed
// on request.

import (
	"errors"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
)

// StoreKey is the Cliamp plugin store key holding the durable record.
const StoreKey = "diagnostics"

const writeIntervalMS = 60_000

// ErrNoPlayerState explains withheld state, where the player answered but had
// no status to publish.
var ErrNoPlayerState = errors.New("no player state available")

// Record is the durable summary status and check report. It is deliberately
// identity-free: a track title, artist, album, and path are all absent, so the
// file cannot leak what was playing.
type Record struct {
	PluginVersion string `json:"plugin_version"`
	Status        string `json:"status"`
	Publishable   bool   `json:"publishable"`
	LastPublishMS int64  `json:"last_publish_ms"`
	LastError     string `json:"last_error"`
	UpdatedMS     int64  `json:"updated_ms"`
}

// Host is the Cliamp surface the diagnostics service reads and writes.
type Host interface {
	Now() (int64, error)
	Status() (string, error)
	Playback() (playback.State, bool, error)
	Load() (Record, error)
	Save(Record) error
}

// Service folds publish attempts into the record and renders diagnostics from
// one live reading plus that record. Cliamp serializes callbacks, so one
// service instance is driven from one callback at a time.
type Service struct {
	version     string
	host        Host
	lastWriteMS int64
}

// New constructs a diagnostics service for one plugin version and host.
func New(version string, host Host) *Service {
	return &Service{version: version, host: host}
}

// RecordPublish folds one publish attempt into the durable record. It saves
// when the verdict changed, and otherwise at most once per interval, because
// playback.state arrives every second and the host replaces the store file
// atomically on every write. A missing or broken store is returned to the
// caller, which logs it without replacing the publish result that caused the
// attempt.
func (s *Service) RecordPublish(state playback.State, haveState bool, publishErr error) error {
	now, err := s.host.Now()
	if err != nil {
		return err
	}
	previous, err := s.host.Load()
	if err != nil {
		return err
	}
	next := previous
	next.PluginVersion = s.version
	next.UpdatedMS = now
	next.Publishable = haveState
	if haveState {
		next.Status = state.Status
	} else if status, statusErr := s.host.Status(); statusErr == nil {
		next.Status = status
	}
	if publishErr != nil {
		next.LastError = publishErr.Error()
	} else if haveState {
		next.LastError = ""
		next.LastPublishMS = now
	}
	if !changed(previous, next) && now-s.lastWriteMS < writeIntervalMS {
		return nil
	}
	if err := s.host.Save(next); err != nil {
		return err
	}
	s.lastWriteMS = now
	return nil
}

// changed compares the durable meaning of two records, ignoring the two clocks
// so a heartbeat alone does not count as a change.
func changed(a, b Record) bool {
	a.UpdatedMS, a.LastPublishMS = 0, 0
	b.UpdatedMS, b.LastPublishMS = 0, 0
	return a != b
}
