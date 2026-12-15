//go:build windows

package discord_test

// This file exercises the Discord IPC client over a named pipe, the transport
// Discord uses on Windows. The stand-in server and the frame codec are shared
// with the Unix tests; only the endpoint differs.

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/diag"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/discord"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/presence"
)

// discordPipe is the first endpoint the client probes, so a listener here is
// the one Connect must reach.
const discordPipe = `\\.\pipe\discord-ipc-0`

// listenDiscordPipe owns Discord's first pipe for one test. A machine already
// running Discord owns it too, and a test cannot stand in for a player that is
// really there, so that case skips rather than reporting a failure the code
// cannot fix.
func listenDiscordPipe(t *testing.T) net.Listener {
	t.Helper()
	listener, err := winio.ListenPipe(discordPipe, nil)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Skip("discord-ipc-0 is already owned by a running Discord")
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	return listener
}

// A pipe in Discord's own name is the endpoint the Windows target list dials, so
// this is the test that proves the named-pipe transport rather than the Unix
// socket one.
func TestDiscordClientHandshakeOverNamedPipe(t *testing.T) {
	listener := listenDiscordPipe(t)
	done := serveDiscordHandshake(listener)

	client := discord.NewClient("123", diag.Discard())
	if err := client.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.SetActivity(&presence.Activity{Details: "Track"}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// A pipe that accepts and then goes silent stands in for Discord refusing the
// handshake. The error has to name the pipe the client tried, because on Windows
// that name is the only clue to which endpoint answered.
func TestDiscordConnectNamesThePipeThatRefusedIt(t *testing.T) {
	listener := listenDiscordPipe(t)

	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		<-time.After(50 * time.Millisecond)
		_ = conn.Close()
	}()

	client := discord.NewClient("123", diag.Discard())
	err := client.Connect(context.Background())
	if err == nil {
		t.Fatal("Connect() succeeded against a pipe that never answered the handshake")
	}
	if !strings.Contains(err.Error(), discordPipe) {
		t.Fatalf("error does not name the pipe that refused us: %v", err)
	}
}

// Quitting Discord closes the pipe; relaunching it publishes a new one under the
// same name. The client has to let go of the dead connection and walk the
// candidates again, because the alternative is presence that stays gone until
// the daemon itself is restarted -- the restart this test exists to make
// unnecessary. The pipe the connection went with is closed first, and the
// second exchange is served by a listener opened on the same name.
func TestDiscordClientReconnectsAfterThePipeRestarts(t *testing.T) {
	listener := listenDiscordPipe(t)
	done := serveDiscordHandshake(listener)

	client := discord.NewClient("123", diag.Discard())
	if err := client.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := client.SetActivity(&presence.Activity{Details: "Track"}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	listener = listenDiscordPipe(t)
	done = serveDiscordHandshake(listener)
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() after Discord restarted: %v", err)
	}
	defer client.Close()
	if err := client.SetActivity(&presence.Activity{Details: "Track"}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
