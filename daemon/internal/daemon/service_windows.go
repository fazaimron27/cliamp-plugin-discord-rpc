package daemon

// This file restarts the daemon's logon task after a release install. A task has
// no try-restart, so the state is read first: a task that is not running is left
// stopped, the same decision the Linux unit makes with systemctl try-restart.

import (
	"context"
	"io"
	"strings"
)

// serviceName is the Scheduled Task the installer registers.
const serviceName = "cliamp-rpcd"

// serviceRestartWarning is what a restart that could not be run leaves behind.
const serviceRestartWarning = "the cliamp-rpcd logon task was not restarted: run Stop-ScheduledTask -TaskName cliamp-rpcd, then Start-ScheduledTask -TaskName cliamp-rpcd, or restart your daemon yourself"

// serviceRestartScript stops and starts the task only when it is running. The
// state is the task's own, not a process lookup: a daemon the user started in a
// terminal is not the task's to stop.
const serviceRestartScript = `$ErrorActionPreference = 'Stop'
$task = Get-ScheduledTask -TaskName 'cliamp-rpcd'
if ($task.State -eq 'Running') {
  Stop-ScheduledTask -TaskName 'cliamp-rpcd'
  Start-ScheduledTask -TaskName 'cliamp-rpcd'
  'restarted'
} else {
  'stopped'
}`

// serviceRestart restarts a running task and leaves a stopped one alone.
//
// PowerShell is already required to run the Windows installer, so the restart
// uses the same host rather than a second mechanism. A missing host, a missing
// task, or a failed stop is a warning: the release is installed either way, and
// the user can start the daemon themselves.
func serviceRestart(ctx context.Context, deps upgradeDeps, out io.Writer) {
	shell, ok := powershellExecutable(deps.lookPath)
	if !ok {
		reportLine(out, "warn", "service", serviceRestartWarning)
		return
	}
	output, err := deps.runner.Run(ctx, "", shell,
		"-NoProfile", "-NonInteractive", "-Command", serviceRestartScript)
	if err != nil {
		replay(out, output)
		reportLine(out, "warn", "service", serviceRestartWarning)
		return
	}
	switch strings.TrimSpace(string(output)) {
	case "restarted":
		reportLine(out, "ok", "service", "restarted "+serviceName)
	case "stopped":
		reportLine(out, "ok", "service", serviceName+" was not running; nothing to restart")
	default:
		replay(out, output)
		reportLine(out, "warn", "service", serviceRestartWarning)
	}
}
