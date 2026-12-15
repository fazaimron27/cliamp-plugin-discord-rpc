//go:build darwin

package discord

// This file is the macOS half of peer verification: LOCAL_PEERCRED reports the
// xucred of the process on the other end of a connected Unix socket, and a peer
// whose uid is not the daemon's own is refused. Linux reads the same fact
// through SO_PEERCRED; a Windows named pipe carries its access control itself.

import (
	"fmt"
	"net"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func verifyPeer(conn net.Conn) error {
	sysConn, ok := conn.(syscall.Conn)
	if !ok {
		return fmt.Errorf("Discord IPC connection does not expose peer credentials")
	}
	rawConn, err := sysConn.SyscallConn()
	if err != nil {
		return fmt.Errorf("get Discord IPC socket: %w", err)
	}
	var cred *unix.Xucred
	var controlErr error
	if err := rawConn.Control(func(fd uintptr) {
		cred, controlErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	}); err != nil {
		return fmt.Errorf("inspect Discord IPC peer: %w", err)
	}
	if controlErr != nil {
		return fmt.Errorf("inspect Discord IPC peer: %w", controlErr)
	}
	if cred == nil || cred.Uid != uint32(os.Geteuid()) {
		if cred == nil {
			return fmt.Errorf("Discord IPC peer credentials unavailable")
		}
		return fmt.Errorf("Discord IPC peer UID %d does not match daemon UID %d", cred.Uid, os.Geteuid())
	}
	return nil
}
