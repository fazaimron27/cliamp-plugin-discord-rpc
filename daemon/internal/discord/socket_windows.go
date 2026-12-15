//go:build windows

package discord

// This file is the Windows half of the transport seam. Discord publishes a
// named pipe rather than a socket, so the candidates are pipe names and the dial
// goes through go-winio, whose connection implements the net.Conn deadlines the
// frame layer already relies on.

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/Microsoft/go-winio"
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

// dialTarget opens one pipe candidate. The bound is per candidate, as it is on
// the Unix half, so a pipe that accepts slowly does not stall the walk to the
// next one.
func dialTarget(ctx context.Context, target string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	return winio.DialPipeContext(ctx, target)
}
