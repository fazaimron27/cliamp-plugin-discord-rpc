package cliamp_test

// This file tests Subscribe against a fake Cliamp socket: the protocol 3
// handshake, the fallback to protocol 2, the structured error it must surface,
// and the snapshots it streams once subscribed. The fake stands in for Cliamp's
// IPC server, so each case drives one exchange without a running Cliamp.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cliampipc "github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/cliamp"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/diag"
)

// fakeRequest mirrors the envelope Cliamp requires before it will serve a
// subscription. Both protocol shapes are decoded into it: protocol 3 carries
// the topics under params, and protocol 2 carries them at the top level.
type fakeRequest struct {
	Version int             `json:"version"`
	ID      string          `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Topics  []string        `json:"topics"`
}

// topics returns the topics from whichever place the request version uses.
func (r fakeRequest) topics() ([]string, error) {
	if len(r.Params) > 0 {
		var params struct {
			Topics []string `json:"topics"`
		}
		if err := json.Unmarshal(r.Params, &params); err != nil {
			return nil, err
		}
		return params.Topics, nil
	}
	return r.Topics, nil
}

// serveFake accepts connections until the test ends, numbering them from one,
// and hands each decoded request to handle. The count is returned so a test can
// prove that a failure did not trigger a retry.
func serveFake(t *testing.T, socket string, handle func(n int, conn net.Conn, request fakeRequest)) *atomic.Int32 {
	t.Helper()
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	var connections atomic.Int32
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			n := int(connections.Add(1))
			scanner := bufio.NewScanner(conn)
			if !scanner.Scan() {
				_ = conn.Close()
				continue
			}
			var request fakeRequest
			if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
				_ = conn.Close()
				continue
			}
			handle(n, conn, request)
			_ = conn.Close()
		}
	}()
	return &connections
}

func writeFrame(t *testing.T, conn net.Conn, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Errorf("encode fake frame: %v", err)
		return
	}
	if _, err := conn.Write(append(data, '\n')); err != nil {
		t.Errorf("write fake frame: %v", err)
	}
}

func writeRawFrame(t *testing.T, conn net.Conn, line string) {
	t.Helper()
	if _, err := conn.Write([]byte(line + "\n")); err != nil {
		t.Errorf("write fake frame: %v", err)
	}
}

func subscriptionAck(version int) map[string]any {
	return map[string]any{"version": version, "id": "discord-rpc-subscribe", "ok": true}
}

func invalidVersionAnswer() map[string]any {
	return map[string]any{
		"version": 2,
		"ok":      false,
		"error": map[string]string{
			"code":    "invalid_version",
			"message": "unsupported protocol version",
		},
	}
}

func playbackEventV2(observed int64, title string) map[string]any {
	return map[string]any{
		"event": cliampipc.PlaybackTopic,
		"time":  observed,
		"data": map[string]any{
			"status": "playing", "title": title, "position": 12, "duration": 200,
		},
	}
}

func playbackEventV3(observedMS int64, title string) map[string]any {
	return map[string]any{
		"version": 3,
		"event":   cliampipc.PlaybackTopic,
		"time_ms": observedMS,
		"data": map[string]any{
			"status": "playing", "title": title, "position": 12, "duration": 200,
		},
	}
}

// A Cliamp 3 server is spoken to in protocol 3: events.subscribe with the
// topics under params, and the event's time_ms recorded as the observed time.
func TestCliampSubscriptionUsesProtocolThree(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "cliamp.sock")
	serveFake(t, socket, func(n int, conn net.Conn, request fakeRequest) {
		if n != 1 {
			t.Errorf("used connection %d; want a single protocol 3 connection", n)
		}
		if request.Version != 3 {
			t.Errorf("request version = %d; want 3", request.Version)
		}
		if request.Method != "events.subscribe" {
			t.Errorf("request method = %q; want events.subscribe", request.Method)
		}
		topics, err := request.topics()
		if err != nil {
			t.Errorf("decode params: %v", err)
		} else if len(topics) != 1 || topics[0] != cliampipc.PlaybackTopic {
			t.Errorf("topics = %v; want [%s]", topics, cliampipc.PlaybackTopic)
		}
		writeFrame(t, conn, subscriptionAck(3))
		writeFrame(t, conn, playbackEventV3(1_700_000_000_000, "Track"))
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sub, err := cliampipc.Subscribe(ctx, socket, diag.Discard())
	if err != nil {
		t.Fatal(err)
	}
	if sub.Protocol != 3 {
		t.Errorf("Protocol = %d; want 3", sub.Protocol)
	}
	select {
	case state := <-sub.States:
		if state.Status != "playing" || state.Title != "Track" || state.Position != 12 {
			t.Fatalf("state = %#v", state)
		}
		if state.ObservedAt != 1_700_000_000 {
			t.Errorf("ObservedAt = %d; want the time_ms value in seconds, 1700000000", state.ObservedAt)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for playback state")
	}
}

// A Cliamp 2.x server answers a protocol 3 subscription with invalid_version.
// The daemon must redial and speak protocol 2, and report the version it
// settled on, so that --check tells the truth about the connection.
func TestCliampSubscriptionFallsBackToVersionTwo(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "cliamp.sock")
	connections := serveFake(t, socket, func(n int, conn net.Conn, request fakeRequest) {
		switch n {
		case 1:
			if request.Version != 3 || request.Method != "events.subscribe" {
				t.Errorf("first request = version %d method %q; want the protocol 3 attempt", request.Version, request.Method)
			}
			writeFrame(t, conn, invalidVersionAnswer())
		case 2:
			if request.Version != 2 || request.Method != "subscribe" {
				t.Errorf("second request = version %d method %q; want the protocol 2 fallback", request.Version, request.Method)
			}
			topics, err := request.topics()
			if err != nil {
				t.Errorf("decode topics: %v", err)
			} else if len(topics) != 1 || topics[0] != cliampipc.PlaybackTopic {
				t.Errorf("topics = %v; want [%s]", topics, cliampipc.PlaybackTopic)
			}
			writeFrame(t, conn, subscriptionAck(2))
			writeFrame(t, conn, playbackEventV2(1500, "Track"))
		default:
			t.Errorf("used connection %d; want exactly one fallback", n)
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sub, err := cliampipc.Subscribe(ctx, socket, diag.Discard())
	if err != nil {
		t.Fatal(err)
	}
	if sub.Protocol != 2 {
		t.Errorf("Protocol = %d; want 2", sub.Protocol)
	}
	select {
	case state := <-sub.States:
		if state.ObservedAt != 1500 {
			t.Errorf("ObservedAt = %d; want the version 2 time value 1500", state.ObservedAt)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for playback state")
	}
	if got := connections.Load(); got != 2 {
		t.Errorf("connections = %d; want 2", got)
	}
}

// A failure other than invalid_version is a real failure. Retrying it in the
// older protocol would present a broken server as the wrong version and could
// connect a second time to something that is not there.
func TestCliampSubscriptionDoesNotFallBackOnAnotherError(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "cliamp.sock")
	connections := serveFake(t, socket, func(n int, conn net.Conn, request fakeRequest) {
		writeFrame(t, conn, map[string]any{
			"version": 3,
			"ok":      false,
			"error": map[string]string{
				"code":    "unavailable",
				"message": "no dispatcher",
			},
		})
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := cliampipc.Subscribe(ctx, socket, diag.Discard()); err == nil {
		t.Fatal("Subscribe() ignored a real error; want a failure")
	} else if !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("err = %v; want it to name the server error", err)
	}
	if got := connections.Load(); got != 1 {
		t.Errorf("connections = %d; want 1, with no fallback", got)
	}
}

// The fallback is spent once. If the version 2 attempt is also refused, the
// daemon reports it rather than looping between the two protocols.
func TestCliampSubscriptionFallsBackOnlyOnce(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "cliamp.sock")
	connections := serveFake(t, socket, func(n int, conn net.Conn, _ fakeRequest) {
		writeFrame(t, conn, invalidVersionAnswer())
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := cliampipc.Subscribe(ctx, socket, diag.Discard())
	if err == nil {
		t.Fatal("Subscribe() accepted two refused versions; want an error")
	}
	if !strings.Contains(err.Error(), "invalid_version") {
		t.Fatalf("err = %v; want it to name the Cliamp error code", err)
	}
	if got := connections.Load(); got != 2 {
		t.Errorf("connections = %d; want 2, one per protocol", got)
	}
}

// The acknowledgment is read before any event, so one that answers a protocol
// we did not negotiate, or that is addressed to a different request, must be
// refused rather than taken as a completed handshake. Either would otherwise
// leave the daemon reading playback for a request Cliamp may never have
// understood.
//
// The fake behaves like a version 2 server: it refuses the first attempt with
// invalid_version, then answers the fallback with the case's reply. Both cases
// carry ok:true, so nothing but the envelope rule can refuse them: a rejected
// handshake would pass this test for the wrong reason.
func TestCliampSubscriptionReportsEveryUnusableAck(t *testing.T) {
	cases := []struct {
		name  string
		reply string
	}{
		{
			name:  "a version we did not negotiate",
			reply: `{"version":1,"id":"discord-rpc-subscribe","ok":true}`,
		},
		{
			name:  "an acknowledgment addressed to a different request",
			reply: `{"version":2,"id":"discord-rpc-something-else","ok":true}`,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			socket := filepath.Join(t.TempDir(), "cliamp.sock")
			serveFake(t, socket, func(_ int, conn net.Conn, request fakeRequest) {
				if request.Version != 2 {
					writeFrame(t, conn, invalidVersionAnswer())
					return
				}
				writeRawFrame(t, conn, testCase.reply)
			})

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if _, err := cliampipc.Subscribe(ctx, socket, diag.Discard()); err == nil {
				t.Fatal("Subscribe() accepted the acknowledgment; want an error")
			}
		})
	}
}

// A rejected subscription must surface Cliamp's structured error rather than a
// JSON decode failure caused by reading the error object as a bare string. Both
// protocols refuse it here, so the error under test is the one from the spent
// fallback.
func TestCliampSubscriptionReportsProtocolError(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "cliamp.sock")
	serveFake(t, socket, func(_ int, conn net.Conn, _ fakeRequest) {
		writeFrame(t, conn, invalidVersionAnswer())
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := cliampipc.Subscribe(ctx, socket, diag.Discard()); err == nil {
		t.Fatal("expected an error for a rejected subscription")
	} else if !strings.Contains(err.Error(), "invalid_version") {
		t.Fatalf("err = %v, want it to name the Cliamp error code", err)
	}
}

// A snapshot the daemon cannot use must not vanish silently. Cliamp answers nil
// when it has no player state, and a snapshot built from that answer carries no
// usable status; discarding it is right, discarding it invisibly is not, because
// the gap it leaves in Discord presence then has no explanation anywhere.
//
// The fake sends the unusable snapshot before a good one. The reader consumes
// frames in order, so receiving the good one proves the bad one was handled, and
// the log line for it must already have been written by then.
func TestCliampSubscriptionReportsDiscardedSnapshot(t *testing.T) {
	t.Parallel()
	socket := filepath.Join(t.TempDir(), "cliamp.sock")
	serveFake(t, socket, func(_ int, conn net.Conn, request fakeRequest) {
		if request.Version != 2 {
			writeFrame(t, conn, invalidVersionAnswer())
			return
		}
		writeFrame(t, conn, subscriptionAck(2))
		writeFrame(t, conn, map[string]any{
			"event": cliampipc.PlaybackTopic,
			"time":  1000,
			"data":  map[string]any{"title": "Track"},
		})
		writeFrame(t, conn, playbackEventV2(1001, "Track"))
	})

	var captured bytes.Buffer
	logger := diag.New(&captured, "cliamp")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sub, err := cliampipc.Subscribe(ctx, socket, logger)
	if err != nil {
		t.Fatal(err)
	}

	select {
	case state := <-sub.States:
		if state.ObservedAt != 1001 {
			t.Fatalf("received the rejected snapshot (time %d), want the one published after it", state.ObservedAt)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for playback state")
	}

	if !strings.Contains(captured.String(), "status") {
		t.Errorf("discarded a snapshot without logging why; log was %q", captured.String())
	}
}
