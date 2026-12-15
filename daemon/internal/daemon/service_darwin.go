//go:build darwin

package daemon

// This file restarts the daemon's launchd agent after a release install. An
// agent has no try-restart, so the loaded state is read first: an agent that is
// not loaded is left stopped, the same decision the Linux unit makes with
// systemctl try-restart.

import (
	"context"
	"fmt"
	"io"
	"os"
)

// serviceName is the launchd label the installer registers.
const serviceName = "com.fazaimron27.cliamp-rpcd"

// serviceRestart restarts a loaded agent and leaves an unloaded one alone.
//
// launchctl print answers whether the job is loaded in this user's GUI domain,
// which is the domain the installer bootstrapped it into. kickstart -k then
// replaces the process with the binary that was just installed. Everything that
// can go wrong is a warning: the release is installed either way, and the user
// can start the daemon themselves.
func serviceRestart(ctx context.Context, deps upgradeDeps, out io.Writer) {
	if _, err := deps.lookPath("launchctl"); err != nil {
		reportLine(out, "warn", "service", serviceRestartWarning())
		return
	}
	target := fmt.Sprintf("gui/%d/%s", os.Getuid(), serviceName)
	if _, err := deps.runner.Run(ctx, "", "launchctl", "print", target); err != nil {
		reportLine(out, "ok", "service", serviceName+" was not running; nothing to restart")
		return
	}
	output, err := deps.runner.Run(ctx, "", "launchctl", "kickstart", "-k", target)
	if err != nil {
		replay(out, output)
		reportLine(out, "warn", "service", serviceRestartWarning())
		return
	}
	reportLine(out, "ok", "service", "restarted "+serviceName)
}

// serviceRestartWarning is what a restart that could not be run leaves behind.
func serviceRestartWarning() string {
	return fmt.Sprintf(
		"the cliamp-rpcd launch agent was not restarted: run launchctl kickstart -k gui/%d/%s, or restart your daemon yourself",
		os.Getuid(), serviceName)
}
