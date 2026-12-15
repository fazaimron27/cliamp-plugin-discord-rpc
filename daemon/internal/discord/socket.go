//go:build !windows

package discord

// This file lists the sockets Discord may be listening on: it builds the
// candidate paths, in Discord's own search order, that the client dials one by
// one until one answers. It is the Unix half of the transport seam; Windows
// publishes a named pipe instead, and socket_windows.go supplies that list.

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"
)

// targets returns Discord IPC candidates in the order used by Discord,
// including common Flatpak, Snap, and distribution-specific subdirectories.
func targets() []string {
	dirs := []string{os.Getenv("XDG_RUNTIME_DIR"), os.Getenv("TMPDIR"), os.Getenv("TMP"), os.Getenv("TEMP"), "/tmp"}
	seen := map[string]bool{}
	var paths []string
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		for _, subdir := range []string{"", "app/com.discordapp.Discord", "snap.discord", "discord"} {
			base := filepath.Join(dir, subdir)
			for index := 0; index < 10; index++ {
				path := filepath.Join(base, fmt.Sprintf("discord-ipc-%d", index))
				if !seen[path] {
					seen[path] = true
					paths = append(paths, path)
				}
			}
		}
	}
	return paths
}

// dialTarget opens one candidate. The bound is per candidate, so a stale socket
// does not stall the walk to the next one.
func dialTarget(ctx context.Context, target string) (net.Conn, error) {
	dialer := net.Dialer{Timeout: 500 * time.Millisecond}
	return dialer.DialContext(ctx, "unix", target)
}
