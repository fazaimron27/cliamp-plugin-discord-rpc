package discord

// This file names the Discord IPC endpoints the guest may ask the host to open.
// The candidate list matches Discord's own search order, including the Flatpak
// and Snap subdirectories, and the exported permission patterns are the exact
// manifest grants the candidate expressions need.

import (
	"fmt"
	"strings"
)

// unixRoots preserves the daemon's search order. Each token is expanded by
// Cliamp's host policy; an unset or unavailable token simply fails its
// candidates.
var unixRoots = []string{
	"$XDG_RUNTIME_DIR",
	"$TMPDIR",
	"$TMP",
	"$TEMP",
	"/tmp",
}

// unixSubdirs lists the directories Discord has used on Unix beyond the direct
// runtime directory.
var unixSubdirs = []string{
	"",
	"app/com.discordapp.Discord",
	"snap.discord",
	"discord",
}

const pipePrefix = `\\.\pipe\`

// PermissionPatterns returns the manifest ipc permissions needed to reach every
// candidate Discord endpoint on Unix and Windows. The bare direct-child
// pattern covers the top-level Unix sockets and Windows named pipes; the
// subdirectory rows cover Flatpak, Snap, and distribution-specific layouts.
func PermissionPatterns() []string {
	patterns := []string{"ipc:discord-ipc-*"}
	for _, root := range unixRoots {
		for _, subdir := range unixSubdirs {
			if subdir == "" {
				continue
			}
			patterns = append(patterns, "ipc:"+root+"/"+subdir+"/discord-ipc-*")
		}
	}
	return patterns
}

// UnixCandidates returns the Unix socket endpoint expressions in Discord's
// search order.
func UnixCandidates() []string {
	var candidates []string
	seen := make(map[string]bool)
	for _, root := range unixRoots {
		for _, subdir := range unixSubdirs {
			prefix := root
			if subdir != "" {
				prefix += "/" + subdir
			}
			for index := 0; index < 10; index++ {
				candidate := fmt.Sprintf("%s/discord-ipc-%d", prefix, index)
				if !seen[candidate] {
					seen[candidate] = true
					candidates = append(candidates, candidate)
				}
			}
		}
	}
	return candidates
}

// WindowsCandidates returns the named-pipe endpoint expressions.
func WindowsCandidates() []string {
	candidates := make([]string, 0, 10)
	for index := 0; index < 10; index++ {
		candidates = append(candidates, pipeCandidate(index))
	}
	return candidates
}

func pipeCandidate(index int) string {
	return fmt.Sprintf("%sdiscord-ipc-%d", pipePrefix, index)
}

// IsPipe reports whether expression names a Windows named pipe.
func IsPipe(expression string) bool {
	return strings.HasPrefix(expression, pipePrefix)
}
