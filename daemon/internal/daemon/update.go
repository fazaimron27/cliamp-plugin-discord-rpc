package daemon

// This file is the self-update, split by half. --upgrade installs the daemon and
// restarts its service; --update installs the plugin through Cliamp. Both together
// install the daemon first and then the plugin, stopping on the first failure.
// It installs forward and never back.
//
// Nothing here runs on its own and nothing here runs inside the service. A
// daemon started by the service manager cannot write the binary it would be
// replacing; installing is a process the user starts, and this program is that
// process.
//
// There is deliberately no way back. Nothing keeps the binary being replaced, so
// an older release is only reachable by installing it from GitHub, and a command
// that re-fetched one would be the same install with a different tag argument
// rather than a second capability. Installing the release a user names is what
// the daemon half does, and a tag older than the running release is refused
// instead of served.
//
// The installing itself is not implemented here. The target release's own
// installer is fetched and run, so the download, attestation, and checksum
// rules have one implementation rather than two that can drift. The plugin half
// is installed through the Cliamp that owns the configured socket rather than
// through whatever cliamp PATH resolves; runningPlayer is where that choice
// lives, because the two Cliamp lines install different plugin formats.
//
// A plugin-only update cannot cross a release line: it refuses a target whose
// major.minor differs from the running daemon and names the combined command.
// The pairing contract is the reason, and --preflight is the installer's gate
// for the other direction — a Cliamp too old to load this release at all.

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	cliampipc "github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/cliamp"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/config"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/diag"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/platform"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/release"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/version"
)

// releaseSource is the slice of the release package the update path needs.
type releaseSource interface {
	Latest(context.Context) (string, error)
	Script(context.Context, string) ([]byte, error)
}

// runner runs one child process and hands back everything it wrote. The real one
// is execRunner; the tests replace it, because the commands and their order are
// the feature.
type runner interface {
	Run(ctx context.Context, dir, name string, args ...string) ([]byte, error)
}

// upgradeDeps is everything the sequence reaches outside itself for, so a test
// can supply all of it.
//
// player resolves the Cliamp that owns the configured socket. It is a dependency
// rather than a direct read for the same reason as the rest: the plugin must be
// installed by the player that will load it, and a test has to be able to put a
// different answer there than the machine would.
//
// goos names the target platform rather than reading runtime.GOOS at each step,
// so the Windows argv and tool list can be asserted on a Linux test run.
type upgradeDeps struct {
	runner   runner
	lookPath func(string) (string, error)
	releases releaseSource
	player   func(string) string
	// pluginVersion reads the release the running plugin reported, or "" when
	// no snapshot is available. --upgrade uses it to name --update when the
	// plugin half is older than the release just installed.
	pluginVersion func(context.Context, string) string
	binary        string
	binDir        string
	goos          string
}

// installerTools are the commands a release install needs beyond the program that
// runs the installer itself.
//
// The Unix list is what install.sh checks on its download branch, plus the
// commands this program invokes or the script checks unconditionally. macOS
// names the BSD checksum tool, because sha256sum is not part of its base system.
// The Windows list is shorter because install.ps1 is PowerShell: its download,
// hash, and zip support are built in, and gh is the one outside command the
// attestation needs.
func installerTools(goos string) []string {
	if goos == "windows" {
		return []string{"gh"}
	}
	if goos == "darwin" {
		return []string{"sh", "awk", "curl", "gh", "shasum", "tar", "uname", "mktemp", "install"}
	}
	return []string{"sh", "awk", "curl", "gh", "sha256sum", "tar", "uname", "mktemp", "install"}
}

// pwshExecutable returns the PowerShell 7 that install.ps1 requires. Windows
// PowerShell 5.1 is not a substitute: the scripts refuse to start under it, so a
// 5.1 host is treated as no host at all.
func pwshExecutable(lookPath func(string) (string, error)) (string, bool) {
	if _, err := lookPath("pwsh"); err == nil {
		return "pwsh", true
	}
	return "", false
}

// missingTools returns the first command an install needs that PATH does not
// hold, or an empty string when it holds them all.
//
// Checking here rather than letting the installer fail means a missing command is
// one sentence naming it, before the first request, instead of an error from
// inside a child process after the update has begun.
func missingTools(goos string, lookPath func(string) (string, error)) string {
	if goos == "windows" {
		if _, ok := pwshExecutable(lookPath); !ok {
			return "pwsh"
		}
	}
	for _, name := range installerTools(goos) {
		if _, err := lookPath(name); err != nil {
			return name
		}
	}
	return ""
}

// installerCommand is how the fetched installer is started on each platform.
//
// The Unix branch hands the script to sh. The Windows branch has to name
// PowerShell 7 and pass -ExecutionPolicy Bypass, because a downloaded .ps1 is not
// allowed to run under the default policy; an enterprise policy that refuses the
// bypass still fails the install rather than silently skipping it. The tag and
// directory are spelled in the flag style each script parses.
func installerCommand(goos, scriptPath, target, binDir string, lookPath func(string) (string, error)) (string, []string, bool) {
	if goos == "windows" {
		shell, ok := pwshExecutable(lookPath)
		if !ok {
			return "", nil, false
		}
		return shell, []string{
			"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
			"-File", scriptPath, "-Version", tag(target), "-BinDir", binDir,
		}, true
	}
	return "sh", []string{scriptPath, "--version", tag(target), "--bin-dir", binDir}, true
}

// explicitTag validates a tag named on the command line, returning the normalized
// release line and whether it may be used.
//
// It is separate from resolveTarget because it must run before the preflight, and
// resolveTarget must run after it. The spec's order is deliberate: a typo in the
// tag is answered immediately, rather than after a PATH complaint about a command
// that a valid run would never have reached.
//
// A tag older than the running release is refused, and the refusal is where that
// rule lives rather than in the installation: a request this command cannot serve
// is answered before anything is fetched, so a user who named the wrong tag is
// told so instead of watching an install they did not want begin. Nothing keeps
// the binary being replaced, so there is no release to go back to and no second
// command that could install one; an older release is only reachable from GitHub
// by hand, and this line is the whole of the refusal.
//
// The running release itself is allowed. Reinstalling it is a request this
// command can serve, and the no-op message resolveTarget prints names it.
func explicitTag(given string, out io.Writer) (string, bool) {
	if given == "" {
		return "", true
	}
	target := version.Normalize(given)
	if !version.IsVersion(target) {
		fmt.Fprintf(out, "not a release tag: %s\n", given)
		return "", false
	}
	if version.Newer(target, version.Number) {
		fmt.Fprintf(out,
			"%s is older than the running v%s, and this command does not install older releases\n",
			tag(target), version.Number)
		return "", false
	}
	return target, true
}

// resolveLatest asks GitHub which release to install when the user named none.
// It reports ok=false when the lookup failed, having already written why.
//
// It does not decide whether that release is worth installing. The daemon half
// treats one that is not newer than the running release as a no-op, while the
// plugin half installs the newest release on its line even when the daemon is
// already there: a plugin can lag its daemon, and refusing on the daemon's
// version would leave that mismatch unfixable by --update.
func resolveLatest(ctx context.Context, releases releaseSource, out io.Writer) (string, bool) {
	latest, err := releases.Latest(ctx)
	if err != nil {
		fmt.Fprintf(out, "could not ask GitHub for the newest release: %v\n", err)
		return "", false
	}
	return version.Normalize(latest), true
}

// installRelease fetches the target release's own installer and runs it.
//
// The installed tag and the bin directory are passed on the command line, and
// the script is written into a fresh temporary directory that it is run from.
// That directory is the point of the whole arrangement: the installer installs
// what sits beside it without verifying anything, so the only safe place to run
// it is somewhere nothing sits beside it. The script's absolute path is passed as
// well as the directory, so the branch it takes depends on where the script is
// rather than on the child honoring its working directory.
//
// The line this reports claims that the attestation and the checksum were
// verified, which is a statement about the installer rather than something this
// program watched happen. It holds because of the two facts above: the empty
// directory forces the download branch, and that branch verifies provenance and
// hash under a failure-stopping script, so an exit status of zero is only
// reachable once both have passed. A release whose installer dropped either check
// would make this line false, which is the one thing to re-read here if that ever
// changes.
func installRelease(ctx context.Context, target, binDir string, deps upgradeDeps, out io.Writer) int {
	script, err := deps.releases.Script(ctx, tag(target))
	if err != nil {
		reportLine(out, "fail", "daemon", fmt.Sprintf("could not fetch the installer for %s: %v", tag(target), err))
		return 1
	}
	dir, err := os.MkdirTemp("", "cliamp-rpc-update.")
	if err != nil {
		reportLine(out, "fail", "daemon", fmt.Sprintf("could not create a working directory: %v", err))
		return 1
	}
	defer os.RemoveAll(dir)

	path := filepath.Join(dir, release.InstallerName(deps.goos))
	if err := os.WriteFile(path, script, 0o600); err != nil {
		reportLine(out, "fail", "daemon", fmt.Sprintf("could not write the installer: %v", err))
		return 1
	}
	command, args, ok := installerCommand(deps.goos, path, target, binDir, deps.lookPath)
	if !ok {
		reportLine(out, "fail", "daemon", "pwsh is not on PATH")
		return 1
	}
	output, err := deps.runner.Run(ctx, dir, command, args...)
	if err != nil {
		replay(out, output)
		reportLine(out, "fail", "daemon", fmt.Sprintf("the installer failed: %v", err))
		return 1
	}
	reportLine(out, "ok", "daemon",
		fmt.Sprintf("v%s -> %s, attestation and checksum verified", version.Number, tag(target)))
	return 0
}

// pluginName is the plugin's name inside Cliamp, which is what trust takes.
const pluginName = "discord-rpc"

// installPlugin updates the plugin half through the Cliamp that owns the
// daemon's socket.
//
// The player is resolved rather than assumed because PATH can name a different
// Cliamp line than the one running: 2.x and 3 install different plugin formats
// under the same ID, and updating the wrong one leaves the player the daemon
// actually talks to on its old plugin. runningPlayer reads the PID Cliamp writes
// beside the socket; when there is no running player, the PATH fallback keeps
// the behavior this command had before.
//
// It is driven rather than described because one command should leave a matched
// pair, and because the daemon half has already been replaced by the time this
// runs: leaving the plugin behind would produce exactly the mismatch the version
// check warns about, from the command that was supposed to prevent it.
//
// The installed plugin is removed first, because Cliamp's install refuses a
// plugin that is already there and offers no way to overwrite one. That removal
// is best effort: install is the step that has to succeed, and on a machine with
// no plugin yet the removal fails for the ordinary reason that there is nothing
// to remove. It is best effort for a second reason too, which is why a failed
// install is reported with the install command — the old copy is already gone by
// then, so that command is a plain re-run rather than one that has to clear the
// way first.
//
// The trust is approved with --yes rather than asked for. Install records the
// trust itself, but without --yes it reads the approval from its own stdin and
// fails outright when there is none to read — so a run started from a script, a
// timer, or anywhere else without a terminal would stop at the plugin half with
// the daemon half already replaced. Update is a command the user chose to run, on
// this project's own release, so the approval is taken as given rather than put
// to a user who has already asked for the install.
//
// A missing cliamp is not a failure of this program's own work, but it does leave
// the pair mismatched, so it is reported with both commands and a false return
// rather than silently skipped.
//
// After a successful install the running player is asked to reload its approved
// code. Cliamp 3 keeps the loaded module in memory, so without this the file on
// disk is the new release while the player the daemon talks to still runs the
// old one, and --check reports a mismatch that the install was supposed to
// remove. The reload is best effort: the new module is already written, and a
// player that refuses to reload is a reason to say so and tell the user to
// restart it, not a reason to call the update failed. Cliamp 2.x writes the same
// socket pid but has no reload subcommand, so support is read from the player's
// own help rather than assumed from the pid; when it is absent there is nothing
// to warn about.
func installPlugin(ctx context.Context, target, socketPath string, deps upgradeDeps, out io.Writer) bool {
	command := "cliamp"
	running := false
	if deps.player != nil {
		if player := deps.player(socketPath); player != "" {
			command = player
			running = true
		}
	}
	if command == "cliamp" {
		if _, err := deps.lookPath("cliamp"); err != nil {
			reportLine(out, "fail", "plugin", "cliamp is not on PATH")
			fmt.Fprintf(out,
				"Run: cliamp plugins remove discord-rpc (harmless if it is not installed), then cliamp plugins install %s@%s\n",
				release.Repository, tag(target))
			return false
		}
	}
	_, _ = deps.runner.Run(ctx, "", command, "plugins", "remove", pluginName)
	output, err := deps.runner.Run(ctx, "", command, "plugins", "install", release.Repository+"@"+tag(target), "--yes")
	if err != nil {
		replay(out, output)
		reportLine(out, "fail", "plugin", fmt.Sprintf("the install failed: %v", err))
		fmt.Fprintf(out, "Run: cliamp plugins install %s@%s\n", release.Repository, tag(target))
		return false
	}
	reportLine(out, "ok", "plugin", "installed "+tag(target))
	reportTrust(out, output)
	if running {
		if _, err := deps.runner.Run(ctx, "", command, "plugins", "reload", pluginName); err != nil {
			if playerSupportsReload(ctx, command, deps) {
				reportLine(out, "warn", "plugin", "the running Cliamp did not reload the plugin; restart Cliamp to load "+tag(target))
			}
		}
	}
	return true
}

// playerSupportsReload reports whether command's plugins command offers reload.
//
// The resolved player is not enough to answer this. Cliamp 2.x writes the same
// socket pid as 3.x and answers "No help topic for 'reload'" when asked, so the
// subcommand list is the evidence: 3.x lists reload there, 2.x does not. A help
// command that fails is treated as no support, which keeps a broken or unusual
// player from turning its missing subcommand into a warning about the update.
func playerSupportsReload(ctx context.Context, command string, deps upgradeDeps) bool {
	output, err := deps.runner.Run(ctx, "", command, "plugins", "--help")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(output), "\n") {
		if fields := strings.Fields(line); len(fields) > 0 && fields[0] == "reload" {
			return true
		}
	}
	return false
}

// trustFacts are what Cliamp says about a plugin it installs, in the order it
// says them, paired with the name this program reports each one under.
var trustFacts = []struct {
	name   string
	prefix string
}{
	{"source", "Source: "},
	{"sha256", "SHA-256: "},
	{"permissions", "Declared permissions: "},
	{"access", "Implicit access: "},
}

// trustIndent puts a step's continuation lines in the same column reportLine puts
// a step's own detail in.
const trustIndent = reportWidth + 1 + statusWidth + 1

// reportTrust prints what Cliamp recorded about the plugin, one fact per line,
// indented under the step that recorded it.
//
// They are read back out of the install's own output rather than fetched again,
// because Cliamp is what computed the hash and read the declared permissions. A
// fact whose line is not in the output is left out rather than guessed at, so a
// Cliamp that words its report differently costs the line and not the update.
func reportTrust(out io.Writer, output []byte) {
	for _, fact := range trustFacts {
		for _, line := range strings.Split(string(output), "\n") {
			if !strings.HasPrefix(line, fact.prefix) {
				continue
			}
			fmt.Fprintf(out, "%*s%-12s %s\n",
				trustIndent, "", fact.name, strings.TrimSpace(line[len(fact.prefix):]))
			break
		}
	}
}

// replay writes a failed command's own output.
//
// Capturing a child's output is what makes a quiet success possible, and it must
// not make a failure quiet as well: when a step fails, the diagnosis is what the
// command said rather than this program's summary of it.
func replay(out io.Writer, output []byte) {
	if len(output) == 0 {
		return
	}
	out.Write(output)
	if output[len(output)-1] != '\n' {
		fmt.Fprintln(out)
	}
}

// upgrade runs the halves the flags name: --upgrade the daemon, --update the
// plugin, both together the daemon and then the plugin.
//
// The order is deliberate. The tag and tool checks make no request, so a bad tag
// or a missing command is answered before anything is fetched. In a combined run
// the daemon is installed first because the plugin step needs the player, not the
// new daemon, and because a failed plugin leaves a new daemon to be started
// against the plugin it no longer matches, which is the mismatch this command
// exists to avoid.
//
// A plugin-only run is the one case that can refuse a release before asking
// GitHub: a target on another major.minor line would leave the running daemon
// paired with a plugin it cannot use. The combined command is the remedy, and
// the newest release is checked the same way an explicit tag is, so neither can
// slip across the line.
func upgrade(ctx context.Context, cfg config.Config, deps upgradeDeps, out io.Writer) int {
	target, ok := explicitTag(cfg.ReleaseTag, out)
	if !ok {
		return 1
	}
	pluginOnly := cfg.ShowUpdate && !cfg.ShowUpgrade
	if pluginOnly && target != "" && version.Relate(target, version.Number) != version.Same {
		refuseReleaseLine(target, out)
		return 1
	}
	if cfg.ShowUpgrade {
		if missing := missingTools(deps.goos, deps.lookPath); missing != "" {
			fmt.Fprintf(out, "required command not found: %s (the release's installer needs it)\n", missing)
			return 1
		}
	}
	if target == "" {
		latest, ok := resolveLatest(ctx, deps.releases, out)
		if !ok {
			return 1
		}
		target = latest
		if !cfg.ShowUpdate && !version.Newer(version.Number, target) {
			fmt.Fprintf(out,
				"v%s is already the newest release; nothing to update. To reinstall it: cliamp-rpcd --upgrade v%s\n",
				version.Number, version.Number)
			return 0
		}
	}
	if pluginOnly && version.Relate(target, version.Number) != version.Same {
		refuseReleaseLine(target, out)
		return 1
	}

	if pluginOnly {
		if !installPlugin(ctx, target, cfg.CliampSocket, deps, out) {
			return 1
		}
		return 0
	}

	binDir := deps.binDir
	if binDir == "" {
		binDir = filepath.Dir(deps.binary)
	}
	fmt.Fprintf(out, "installing %s into %s, then restarting %s\n", tag(target), binDir, serviceName)
	if code := installRelease(ctx, target, binDir, deps, out); code != 0 {
		return code
	}
	if !cfg.ShowUpdate {
		serviceRestart(ctx, deps, out)
		if note := pluginUpdateNote(ctx, target, cfg.CliampSocket, deps); note != "" {
			fmt.Fprintln(out, note)
		}
		return 0
	}
	pluginInstalled := installPlugin(ctx, target, cfg.CliampSocket, deps, out)
	if pluginInstalled {
		serviceRestart(ctx, deps, out)
	}
	if !pluginInstalled {
		return 1
	}
	return 0
}

// refuseReleaseLine explains a plugin-only update that would cross a release
// line. The daemon and the plugin are one pairing: installing a plugin for a
// line the running daemon is not on produces exactly the mismatch --check
// reports, and the combined command is what installs both.
func refuseReleaseLine(target string, out io.Writer) {
	fmt.Fprintf(out,
		"%s is on a different release line than the running daemon v%s; install matching halves with: cliamp-rpcd --upgrade --update\n",
		tag(target), version.Number)
}

// pluginUpdateNote names --update when the plugin is older than the release the
// daemon half just installed. It is a note rather than a failure: --upgrade did
// the job it was asked to do, and the plugin is a separate command on purpose.
//
// The version comes from the retained snapshot, which is read-only and needs no
// plugin directory: a stopped player or an old plugin simply produces no note.
func pluginUpdateNote(ctx context.Context, target, socketPath string, deps upgradeDeps) string {
	if deps.pluginVersion == nil || socketPath == "" {
		return ""
	}
	reported := version.Normalize(deps.pluginVersion(ctx, socketPath))
	if reported == "" || !version.Newer(reported, target) {
		return ""
	}
	return fmt.Sprintf(
		"note: plugin v%s is installed, %s is available; update it with: cliamp-rpcd --update",
		reported, tag(target),
	)
}

// Preflight checks whether the installed Cliamp can run this release and
// returns the process exit code: 0 when it can or when no player is present,
// non-zero when a found player is too old.
//
// A missing player passes because the daemon may be installed before Cliamp is,
// and an install that refused that order would be refusing the documented first
// step. A found player is checked with the same evidence --upgrade uses for its
// reload warning: the plugins help lists reload only in Cliamp 3.
func Preflight(ctx context.Context, cfg config.Config) int {
	return preflight(ctx, cfg, newUpgradeDeps(), os.Stdout)
}

// preflight is Preflight with the outside world injected, so the three outcomes
// can be driven without a player on the machine.
func preflight(ctx context.Context, cfg config.Config, deps upgradeDeps, out io.Writer) int {
	command := ""
	if deps.player != nil {
		command = deps.player(cfg.CliampSocket)
	}
	if command == "" && deps.lookPath != nil {
		if path, err := deps.lookPath("cliamp"); err == nil {
			command = path
		}
	}
	if command == "" {
		fmt.Fprintln(out, "ok: no Cliamp is running; install Cliamp 3 before enabling the plugin")
		return 0
	}
	if playerSupportsReload(ctx, command, deps) {
		fmt.Fprintf(out, "ok: %s is a Cliamp 3 player\n", command)
		return 0
	}
	fmt.Fprintf(out,
		"fail: %s is not Cliamp 3; this release needs Cliamp 3 or newer, so install it before enabling the plugin\n",
		command)
	return 1
}

// execRunner runs a child with its output captured rather than shown.
//
// Nothing a child prints reaches the terminal on its own. The download progress
// meters, the attestation dump, and the installer's own advice for a first-time
// install are all noise around a command whose answer is one line, and no flag
// turns them off: the installers offer no quiet flag, and gh's attestation
// verify offers none. So the update reports in its own words
// and replays a child's output only when that child failed, where it is the
// diagnosis rather than the noise.
//
// Stdin is deliberately empty. Inheriting the terminal is what would let a prompt
// be answered by hand, but with the output captured that prompt would be invisible
// and the run would hang on it — gh asking for a login is the case that happens.
// An empty stdin turns the same situation into a failure that can be read.
//
// An empty dir leaves the child in this process's working directory, which is
// what the plugin and restart steps want: they are the user's own commands and
// should see the user's own directory.
type execRunner struct{}

// Run runs one command, returning what it wrote and its failure as the error.
//
// The same buffer takes both streams, which exec notices and serves with a single
// pipe, so the output arrives in the order the child wrote it rather than in two
// blocks to be interleaved afterwards.
//
// Running before reading is not a style choice: a return statement evaluates its
// operands left to right, so `output.Bytes(), command.Run()` reads the buffer
// before the child has written to it and hands back nothing at all.
func (r execRunner) Run(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, name, args...)
	command.Dir = dir
	var output bytes.Buffer
	command.Stdout = &output
	command.Stderr = &output
	err := command.Run()
	return output.Bytes(), err
}

// executablePath is the running binary's own path, which is where a release
// install replaces it.
//
// os.Executable cannot fail on the platforms this ships to, so the fallback is
// for a case that should not arise rather than one that does: a path from
// os.Args[0] is still better than refusing to update.
func executablePath() string {
	path, err := os.Executable()
	if err != nil {
		return os.Args[0]
	}
	return path
}

// newUpgradeDeps is the production wiring, gathered in one place so the sequence
// reaches outside itself in exactly one way rather than at each step's call site.
//
// It takes no writer now that the runner captures: a child's output goes to the
// report only through the step that ran it, which is what keeps a failure's
// diagnosis from arriving before the step that failed.
func newUpgradeDeps() upgradeDeps {
	return upgradeDeps{
		runner:        execRunner{},
		lookPath:      exec.LookPath,
		releases:      release.New(),
		player:        runningPlayer,
		pluginVersion: reportedPluginVersion,
		binary:        executablePath(),
		binDir:        os.Getenv("CLIAMP_RPC_BIN_DIR"),
		goos:          runtime.GOOS,
	}
}

// runningPlayer returns the executable of the Cliamp that owns socketPath, or
// an empty string when no player is running.
//
// Cliamp writes the owning process's PID beside its socket, so that file is the
// one link from the socket the daemon uses to the binary that loads plugins.
// PATH does not answer the question: a machine can run a Cliamp 3 build from a
// checkout while the released 2.x binary is still first on PATH, and the two
// lines install different plugin formats. Resolving the PID's executable here is
// what makes the plugin half land on the player the daemon is talking to.
//
// Everything that can go wrong means "no running player": a missing or malformed
// pid file, a process that has exited, or a socket path with no adjacent file.
// The caller falls back to PATH for those, which is the ordinary case for a
// stopped player. A running Cliamp 2.x does write the pid, so this function
// returns it too; whether that player can reload is a separate question answered
// by playerSupportsReload.
func runningPlayer(socketPath string) string {
	if socketPath == "" {
		return ""
	}
	pidBytes, err := os.ReadFile(socketPath + ".pid")
	if err != nil {
		return ""
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	if err != nil || pid <= 0 {
		return ""
	}
	exe, err := platform.ProcessExecutable(pid)
	if err != nil {
		return ""
	}
	return exe
}

// reportedPluginVersion reads the release the running plugin reported in its
// newest snapshot, or "" when there is no snapshot to read.
//
// It is a short-lived subscription rather than a Cliamp command, so it answers
// from what the player already publishes and never writes the plugin directory.
// Every failure means the same thing to the caller: no note, because a stopped
// player or a plugin too old to report its version is not evidence the plugin is
// behind.
func reportedPluginVersion(ctx context.Context, socketPath string) string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	states, err := cliampipc.Subscribe(ctx, socketPath, diag.Discard())
	if err != nil {
		return ""
	}
	select {
	case state, ok := <-states:
		if !ok {
			return ""
		}
		return state.PluginVersion
	case <-ctx.Done():
		return ""
	}
}

// Update installs the plugin half, or the tag the user named, and returns the
// process exit code: 0 when the plugin was installed, non-zero when it was not.
//
// A named tag must not be older than the running release, and it must be on the
// daemon's release line; explicitTag and upgrade are where those are refused and
// where the reasoning for each lives.
//
// It runs the same way whatever started it. Started by hand it writes the plugin
// through Cliamp; started by the service it fails, because Cliamp is the user's
// process and the hardened daemon has no way to reach it.
func Update(ctx context.Context, cfg config.Config) int {
	return upgrade(ctx, cfg, newUpgradeDeps(), os.Stdout)
}
