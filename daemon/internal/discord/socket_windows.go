//go:build windows

package discord

// This file is the Windows half of the transport seam. Discord publishes a
// named pipe rather than a socket, so the candidates are pipe names and the
// dial has to go through a pipe-aware client. That client arrives with the
// Windows runtime; until then the seam names the pipe it would open rather than
// failing with a Unix path Windows never served.

import (
	"context"
	"errors"
	"fmt"
	"net"
)

// discordPipes is how many Discord IPC pipes a client probes, matching
// Discord's own walk from 0 through 9.
const discordPipes = 10

// targets returns the named-pipe candidates Discord may be listening on.
func targets() []string {
	paths := make([]string, 0, discordPipes)
	for index := 0; index < discordPipes; index++ {
		paths = append(paths, fmt.Sprintf(`\\.\pipe\discord-ipc-%d`, index))
	}
	return paths
}

// dialTarget reports that the Windows pipe dial is not implemented yet.
func dialTarget(_ context.Context, _ string) (net.Conn, error) {
	return nil, errors.New("Discord named-pipe IPC is not available on Windows yet")
}
