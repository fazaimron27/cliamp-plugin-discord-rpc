package cliamp

// This file is the request half of the ipc transport. Where client.go streams
// events for as long as a subscription lives, this asks one question and reads
// one answer over a connection of its own. The daemon uses it for the artwork
// Cliamp holds but never publishes to plugins, so nothing here is fatal: a
// failure is the absence of artwork, and the caller treats it as one.
//
// Version 3 returns the state itself in result; version 2 wraps it in snapshot.
// The same fallback as the subscription applies, so the daemon asks once in the
// newer protocol and retries in the older one only when the server says the
// version is unknown.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// stateID identifies this request so an answer meant for a different request is
// reported rather than read as the answer to this one.
const stateID = "discord-rpc-state"

// stateRequestFrame is the frame that asks Cliamp for its runtime state. The
// version decides whether the answer carries result or snapshot.
type stateRequestFrame struct {
	Version int    `json:"version"`
	ID      string `json:"id"`
	Method  string `json:"method"`
}

// SnapshotTrack is the track a state answer describes. Path is the track's
// identity for this daemon, and it is the same value the plugin publishes, so
// an answer can be matched to the track it is about.
type SnapshotTrack struct {
	Path        string `json:"path"`
	AlbumArtURL string `json:"album_art_url"`
}

// Snapshot is the part of one state answer the daemon reads. Everything else
// Cliamp reports about its runtime is left undecoded, because nothing else is
// this side's to act on.
type Snapshot struct {
	Track SnapshotTrack `json:"track"`
}

// State asks Cliamp for its runtime state and returns the current track and the
// artwork URL it holds for it.
//
// It runs on its own short-lived connection rather than on the subscription, so
// a slow or absent answer cannot disturb the event stream the daemon depends
// on. Every unusable answer is an error rather than an empty snapshot, because
// an empty snapshot is indistinguishable from a track the player holds no
// artwork for.
func State(ctx context.Context, socketPath string) (Snapshot, error) {
	reply, version, err := stateAttempt(ctx, socketPath, protocolThree)
	if err != nil {
		return Snapshot{}, err
	}
	if reply.invalidVersion() {
		reply, version, err = stateAttempt(ctx, socketPath, protocolTwo)
		if err != nil {
			return Snapshot{}, err
		}
	}
	if err := reply.checkState(version); err != nil {
		return Snapshot{}, err
	}

	raw := reply.Snapshot
	if version == protocolThree {
		raw = reply.Result
	}
	if len(raw) == 0 {
		return Snapshot{}, errors.New("Cliamp state response carried no state")
	}
	var snapshot Snapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return Snapshot{}, fmt.Errorf("decode Cliamp state response: %w", err)
	}
	return snapshot, nil
}

// stateAttempt sends one state request in the given protocol and reads the
// answer on the same connection. The connection is closed before returning:
// unlike the subscription there is nothing left to read on it.
func stateAttempt(ctx context.Context, socketPath string, version int) (response, int, error) {
	conn, err := dial(ctx, socketPath)
	if err != nil {
		return response{}, version, err
	}
	defer conn.Close()

	request := stateRequestFrame{
		Version: version,
		ID:      stateID,
		Method:  "state.get",
	}
	if err := writeRequest(conn, request); err != nil {
		return response{}, version, fmt.Errorf("request Cliamp state: %w", err)
	}
	reply, err := readReply(newScanner(conn))
	if err != nil {
		return response{}, version, fmt.Errorf("read Cliamp state response: %w", err)
	}
	return reply, version, nil
}

// checkState validates the parts of an answer that decide whether its state may
// be read at all. The envelope is checked by the rule both callers share,
// against the version that produced the answer.
func (r response) checkState(version int) error {
	return r.checkEnvelope(stateID, "state", version)
}
