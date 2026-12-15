package cliamp_test

// This file tests the state request against a fake Cliamp socket: the protocol
// 3 request and its result, and the answers that must be reported as failures
// rather than read as an empty track. An empty track is indistinguishable from
// "the player holds no artwork", so a malformed reply that decoded to one would
// silently disable the tier that depends on it.

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cliampipc "github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/cliamp"
)

// invalidVersionLine is what a protocol 2 server answers a protocol 3 request
// with: the request was understood, and its version was refused.
const invalidVersionLine = `{"version":2,"ok":false,"error":{"code":"invalid_version","message":"unsupported protocol version"}}`

// serveState hands each connection to handle and records every request it saw,
// so a test can inspect the exchange as well as the decode. The handler writes
// its own answer, because one case deliberately lets the client hang up before
// the reply is finished.
func serveState(t *testing.T, socket string, handle func(n int, conn net.Conn, request fakeRequest)) <-chan fakeRequest {
	t.Helper()
	requests := make(chan fakeRequest, 4)
	serveFake(t, socket, func(n int, conn net.Conn, request fakeRequest) {
		requests <- request
		handle(n, conn, request)
	})
	return requests
}

// TestStateReadsProtocolThreeState covers the exchange: a protocol 3 state.get
// whose answer carries the state itself in result.
func TestStateReadsProtocolThreeState(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "cliamp.sock")
	requests := serveState(t, socket, func(_ int, conn net.Conn, request fakeRequest) {
		if request.Version != 3 {
			t.Errorf("request version = %d; want 3", request.Version)
		}
		if request.Method != "state.get" {
			t.Errorf("request method = %q; want state.get", request.Method)
		}
		writeRawFrame(t, conn, `{"version":3,"id":"discord-rpc-state","ok":true,"result":{"track":{"path":"spotify:track:abc","album_art_url":"https://i.scdn.co/image/x"}}}`)
	})

	snapshot, err := cliampipc.State(context.Background(), socket)
	if err != nil {
		t.Fatalf("State() error = %v", err)
	}
	if snapshot.Track.Path != "spotify:track:abc" {
		t.Errorf("Track.Path = %q; want the player's path", snapshot.Track.Path)
	}
	if snapshot.Track.AlbumArtURL != "https://i.scdn.co/image/x" {
		t.Errorf("Track.AlbumArtURL = %q; want the artwork URL", snapshot.Track.AlbumArtURL)
	}

	first := <-requests
	if first.Version != 3 {
		t.Errorf("first request version = %d; want 3", first.Version)
	}
	select {
	case extra := <-requests:
		t.Errorf("made a second request (version %d); want one", extra.Version)
	case <-time.After(50 * time.Millisecond):
	}
}

// A protocol 2 answer is a player line this release cannot use, so the state
// request reports it as such instead of asking again in the older protocol.
func TestStateRefusesProtocolTwo(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "cliamp.sock")
	requests := serveState(t, socket, func(_ int, conn net.Conn, _ fakeRequest) {
		writeRawFrame(t, conn, invalidVersionLine)
	})

	_, err := cliampipc.State(context.Background(), socket)
	if err == nil {
		t.Fatal("State() accepted a protocol 2 answer; want an error")
	}
	for _, want := range []string{"invalid_version", "Cliamp 3"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v; want it to name %q", err, want)
		}
	}
	first := <-requests
	if first.Version != 3 {
		t.Errorf("first request version = %d; want 3", first.Version)
	}
	select {
	case extra := <-requests:
		t.Errorf("made a second request (version %d); want no fallback", extra.Version)
	case <-time.After(50 * time.Millisecond):
	}
}

// TestStateDoesNotRetryAnotherError keeps a real failure from being presented
// as the wrong protocol. Only invalid_version names a player line, and even that
// is not retried.
func TestStateDoesNotRetryAnotherError(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "cliamp.sock")
	requests := serveState(t, socket, func(_ int, conn net.Conn, _ fakeRequest) {
		writeRawFrame(t, conn, `{"version":3,"id":"discord-rpc-state","ok":false,"error":{"code":"unavailable","message":"no dispatcher"}}`)
	})

	if _, err := cliampipc.State(context.Background(), socket); err == nil {
		t.Fatal("State() ignored a real error; want a failure")
	} else if !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("err = %v; want it to name the server error", err)
	}

	first := <-requests
	if first.Version != 3 {
		t.Errorf("first request version = %d; want 3", first.Version)
	}
	select {
	case extra := <-requests:
		t.Errorf("made a second request (version %d); want no retry", extra.Version)
	case <-time.After(50 * time.Millisecond):
	}
}

// TestStateReportsEveryUnusableAnswer is the guard that keeps a broken reply
// from being read as an empty track. Each case below is an answer Cliamp can
// legitimately produce, and each must be an error.
func TestStateReportsEveryUnusableAnswer(t *testing.T) {
	cases := []struct {
		name  string
		reply string
	}{
		{
			name:  "a server that rejects the version",
			reply: invalidVersionLine,
		},
		{
			name:  "a version we did not ask for, with nothing else wrong with it",
			reply: `{"version":1,"id":"discord-rpc-state","ok":true,"result":{}}`,
		},
		{
			name:  "an answer addressed to a different request",
			reply: `{"version":3,"id":"discord-rpc-something-else","ok":true,"result":{}}`,
		},
		{
			name:  "a structured error",
			reply: `{"version":3,"id":"discord-rpc-state","ok":false,"error":{"code":"unavailable","message":"no dispatcher"}}`,
		},
		{
			name:  "a failure with no error object",
			reply: `{"version":3,"id":"discord-rpc-state","ok":false}`,
		},
		{
			name:  "a success with no state",
			reply: `{"version":3,"id":"discord-rpc-state","ok":true}`,
		},
		{
			name:  "a state that is not an object",
			reply: `{"version":3,"id":"discord-rpc-state","ok":true,"result":"nope"}`,
		},
		{
			name:  "an undecodable frame",
			reply: `{"version":3,`,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			socket := filepath.Join(t.TempDir(), "cliamp.sock")
			serveState(t, socket, func(_ int, conn net.Conn, _ fakeRequest) {
				writeRawFrame(t, conn, testCase.reply)
			})
			if snapshot, err := cliampipc.State(context.Background(), socket); err == nil {
				t.Fatalf("State() = %+v, nil; want an error", snapshot)
			}
		})
	}
}

// TestStateReportsAnOversizedReply covers the buffer cap. A reply past the
// scanner's limit must be reported, not truncated: a truncated frame that
// happened to decode would read as a track with no artwork, which is the
// failure mode that disables the player tier without saying so. The client
// hangs up once the frame passes its cap, so the ignored write error below is
// the behavior under test rather than a broken fake.
func TestStateReportsAnOversizedReply(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "cliamp.sock")
	padding := strings.Repeat("x", 256*1024)
	oversized := `{"version":3,"id":"discord-rpc-state","ok":true,"result":{"track":{"path":"` + padding + `"}}}`
	serveState(t, socket, func(_ int, conn net.Conn, _ fakeRequest) {
		_, _ = conn.Write([]byte(oversized + "\n"))
	})

	if _, err := cliampipc.State(context.Background(), socket); err == nil {
		t.Fatal("State() succeeded on an oversized reply; want an error")
	}
}

// TestStateReportsAMissingSocket covers the daemon's normal case on a machine
// where Cliamp is not running.
func TestStateReportsAMissingSocket(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "absent.sock")
	if _, err := cliampipc.State(context.Background(), socket); err == nil {
		t.Fatal("State() succeeded with no listener; want an error")
	}
}

// TestStateReportsASilentListener covers a connection that closes without
// answering, which must not read as an empty track either.
func TestStateReportsASilentListener(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "cliamp.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		_ = conn.Close()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := cliampipc.State(ctx, socket); err == nil {
		t.Fatal("State() succeeded against a listener that never answered; want an error")
	}
}
