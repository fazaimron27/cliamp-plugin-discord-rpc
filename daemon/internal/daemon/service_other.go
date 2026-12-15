//go:build !linux && !windows && !darwin

package daemon

// This file is the service seam on platforms whose service manager work has not
// landed. Linux, macOS, and Windows have their own files; an install elsewhere
// succeeds and says plainly that the running daemon was not restarted.

import (
	"context"
	"io"
)

// serviceName is the name the daemon's service will carry when this platform
// gets one.
const serviceName = "cliamp-rpcd"

// serviceRestartWarning is what a restart that could not be run leaves behind.
const serviceRestartWarning = "the running daemon was not restarted: start it again yourself to load the release that was just installed"

// serviceRestart reports that this platform has no restart command yet.
func serviceRestart(ctx context.Context, deps upgradeDeps, out io.Writer) {
	reportLine(out, "warn", "service", serviceRestartWarning)
}
