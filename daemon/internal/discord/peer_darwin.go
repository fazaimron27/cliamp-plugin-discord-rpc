//go:build darwin

package discord

// This file is the macOS peer-verification slot. LOCAL_PEERCRED and its xucred
// payload arrive with the macOS runtime work; macOS ships no supported daemon
// yet, so this is a compile-time placeholder rather than a policy decision about
// which peers to trust.

import "net"

func verifyPeer(net.Conn) error { return nil }
