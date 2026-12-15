//go:build !linux && !darwin

package discord

// This file is the peer-verification fallback for platforms with neither Unix
// socket credentials nor a Darwin implementation. A Windows named pipe carries
// its access control in the pipe itself: Discord creates it for the logged-in
// user, and only that user can open it, so there is no socket credential left
// to read.

import "net"

func verifyPeer(net.Conn) error { return nil }
