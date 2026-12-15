//go:build darwin

package discord

// This file pins the macOS peer check against a real AF_UNIX pair. The check
// reads the peer's xucred and compares its uid with the daemon's own, so the
// test can exercise the accepting path with a socket this process opened; the
// refusing shape is a connection whose concrete type carries no credentials.

import (
	"net"
	"path/filepath"
	"testing"
)

// plainConn is a net.Conn with no syscall.Conn underneath, which is what a
// connection that cannot report peer credentials looks like to the check.
type plainConn struct{ net.Conn }

// A socket opened by this process belongs to this user, so the check accepts it.
// The failure this guards against is a check that refuses every peer, which
// would leave Rich Presence broken on a correct install.
func TestVerifyPeerAcceptsASocketFromTheSameUser(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "peer.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			close(accepted)
			return
		}
		accepted <- conn
	}()

	client, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, ok := <-accepted
	if !ok {
		t.Fatal("the test listener did not accept the connection")
	}
	defer server.Close()

	if err := verifyPeer(client); err != nil {
		t.Fatalf("verifyPeer() rejected a socket from the same user: %v", err)
	}
}

// A connection that exposes no peer credentials is refused rather than trusted.
// The alternative is a check that silently treats an unreadable peer as the
// right one, which is the failure mode the Linux implementation avoids too.
func TestVerifyPeerRejectsAConnectionWithoutPeerCredentials(t *testing.T) {
	if err := verifyPeer(plainConn{}); err == nil {
		t.Fatal("verifyPeer() accepted a connection that reports no peer credentials")
	}
}
