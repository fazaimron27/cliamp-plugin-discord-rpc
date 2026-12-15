package daemon

// This file restarts the daemon's systemd user unit after a release install. It
// is the Linux implementation of the service seam; Windows and the platforms
// without a service manager have their own files.

import (
	"context"
	"io"
)

// serviceName is the systemd user unit a release installs.
const serviceName = "cliamp-rpcd.service"

// serviceRestartWarning is what a restart that could not be run leaves behind.
const serviceRestartWarning = "cliamp-rpcd.service was not restarted: run systemctl --user try-restart cliamp-rpcd.service, or restart your daemon yourself"

// serviceRestart restarts a running daemon and says nothing about a stopped one.
//
// try-restart rather than restart: the installer leaves the unit installed,
// disabled, and stopped, and a restart would start it for a user who deliberately
// runs the daemon in a terminal — possibly while that daemon is still running and
// holding the socket. A restart that could not be run is a warning, because
// try-restart cannot report "nothing was running" as distinct from "restarted",
// and because a machine without systemd is doing nothing wrong.
func serviceRestart(ctx context.Context, deps upgradeDeps, out io.Writer) {
	if _, err := deps.lookPath("systemctl"); err != nil {
		reportLine(out, "warn", "service", serviceRestartWarning)
		return
	}
	output, err := deps.runner.Run(ctx, "", "systemctl", "--user", "try-restart", serviceName)
	if err != nil {
		replay(out, output)
		reportLine(out, "warn", "service", serviceRestartWarning)
		return
	}
	reportLine(out, "ok", "service", "restarted "+serviceName)
}
