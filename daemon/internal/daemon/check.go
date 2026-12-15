package daemon

// This file is the diagnostic behind cliamp-rpcd --check: it probes the
// environment the daemon runs in and prints one line per probe, so that "nothing
// shows up on Discord" has an answer rather than a guess.
//
// The probes differ in what a bad answer costs. A Cliamp subscription the daemon
// needs cannot be worked around, and fails; everything optional — artwork, and
// even an unreadable config file, since the built-in defaults are a working
// configuration — warns and leaves the exit code alone. A working setup is
// therefore never reported as broken, and a broken one cannot exit 0.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/artwork"
	cliampipc "github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/cliamp"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/config"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/diag"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/discord"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/playback"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/release"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/version"
)

// checkTimeout bounds the whole diagnostic. Every probe is a local socket or a
// single HTTP request, so a slow answer means the environment is broken rather
// than busy.
const checkTimeout = 10 * time.Second

// snapshotWait bounds the wait for Cliamp's retained snapshot. A plugin that has
// published anything replays its newest snapshot immediately; one that never has
// sends nothing at all, so this must not hold up the report.
const snapshotWait = time.Second

// validator is the slice of the artwork resolver a diagnostic needs. The run
// loop never validates a key, so this is deliberately narrower than
// artworkResolver.
type validator interface {
	Validate(context.Context) error
}

// Check probes the runtime environment, writes a report, and returns the process
// exit code: 0 when the daemon could run, 1 when something it needs is
// unavailable. Optional features warn rather than fail, so a working setup is
// never reported as broken.
//
// The Discord client is silenced: it logs its connection line with a timestamp
// that would land in the middle of a deliberately timestamp-free report, and
// nothing is lost, since every outcome it would announce already appears in the
// report as a line of its own. The discarding logger it is handed is what
// replaces the process-wide redirect this once performed, which had to be put
// back afterwards and would have raced anything else in the process that logs.
//
// The release check is the last line and the only probe that leaves this
// machine. It is bounded by the same ten seconds as the rest, and it can only
// warn: see checkReport.
func Check(ctx context.Context, cfg config.Config) int {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()

	return checkReport(ctx, cfg,
		discord.NewClient(cfg.ApplicationID, diag.Discard()),
		artwork.NewLastFM(cfg.LastFMAPIKey),
		release.New(),
		os.Stdout,
	)
}

// check is the report itself. Its probes run in a deliberate order: Cliamp comes
// first because the subscription is the call that exercises the protocol
// envelope, and a player that refuses it is reported here rather than appearing
// as a silent absence of events. The plugin's release is read from that same
// retained snapshot.
//
// Discord is probed with a real handshake, because "the socket exists" and
// "Discord accepts us" are different answers and only the second one matters.
// Artwork is probed in the knowledge that a missing or rejected key leaves the
// daemon fully functional, so neither outcome is a hard failure.
//
// The config probe asks whether the daemon can use the file, which is not what
// os.Stat answers: a directory stat succeeds while being no config file at all,
// so the probe reported ok for a path that contributes nothing. Reading it is
// what Load does, so reading it is what this reports on. An unusable config is
// still not a hard failure, since the built-in defaults are a working
// configuration, so it warns and the exit code stays 0. A key 2.0 no longer reads
// is reported here for the same reason: it does nothing now, and the user should
// learn its name while it is still in their file.
//
// The report goes to stdout without timestamps, matching --version: it is a
// result to read or pipe, not a log.
func check(ctx context.Context, cfg config.Config, client discordClient, resolver validator, out io.Writer) int {
	code := 0
	line := func(status, probe, detail string) {
		reportLine(out, status, probe, detail)
	}
	fail := func(probe, detail string) {
		line("fail", probe, detail)
		code = 1
	}

	fmt.Fprintf(out, "cliamp-rpcd %s\n\n", version.Number)

	states, err := cliampipc.Subscribe(ctx, cfg.CliampSocket, diag.Discard())
	if err != nil {
		fail("cliamp", err.Error())
		line("skip", "plugin", "not readable without a Cliamp subscription")
	} else {
		line("ok", "cliamp", fmt.Sprintf("subscribed to %s at %s over IPC v%d", cliampipc.PlaybackTopic, cfg.CliampSocket, cliampipc.Protocol))
		status, detail := pluginVersion(ctx, states)
		line(status, "plugin", detail)
		if status == "fail" {
			code = 1
		}
	}

	if err := client.Connect(ctx); err != nil {
		fail("discord", err.Error())
	} else {
		line("ok", "discord", fmt.Sprintf("handshake completed as application %s", redact(cfg.ApplicationID)))
		_ = client.Close()
	}

	if cfg.LastFMAPIKey == "" {
		line("warn", "last.fm", "no API key configured, so MusicBrainz supplies the pages and residue covers")
	} else if err := resolver.Validate(ctx); err != nil {
		line("warn", "last.fm", err.Error())
	} else {
		line("ok", "last.fm", "the API key was accepted")
	}

	if settings := cfg.DeprecatedSettings(); len(settings) > 0 {
		line("warn", "config", fmt.Sprintf("%s in %s ignored since 2.0", strings.Join(settings, ", "), cfg.CliampConfig))
	} else if _, err := os.ReadFile(cfg.CliampConfig); err != nil {
		var pathError *os.PathError
		if errors.As(err, &pathError) {
			err = pathError.Err
		}
		line("warn", "config", fmt.Sprintf("%s is not readable, using defaults: %v", cfg.CliampConfig, err))
	} else {
		line("ok", "config", cfg.CliampConfig)
	}

	return code
}

// reportWidth and statusWidth are the two columns that make a report a table.
// They are named because the detail column's position is not private to
// reportLine: update.go indents a step's continuation lines to meet it.
const (
	reportWidth = 9
	statusWidth = 5
)

// reportLine writes one probe's line: the probe's name, then its status, then
// whatever the probe has to say. The two widths are what make the report a
// table, so every writer of a line goes through here rather than restating the
// format — there are two of them now, and a report whose columns line up in one
// section and not the other is worse than either.
func reportLine(out io.Writer, status, probe, detail string) {
	fmt.Fprintf(out, "%-*s %-*s %s\n", reportWidth, probe, statusWidth, status, detail)
}

// reportRelease prints whether a newer release exists, and does not touch the
// exit code.
//
// It has four answers: this release is the newest, a newer release exists, this
// build is ahead of the newest published release, or the lookup failed. The
// ahead case keeps the line faithful when a local build names a version GitHub
// has not published; without it, the report would print the running version and
// claim a release that does not exist.
//
// A newer release is not a broken setup and neither is a GitHub that could not
// be reached, so both warn. The contract this file opens with is that a working
// configuration is never reported as broken, and a user may be gating a start on
// this program's exit code.
//
// It is called from checkReport rather than from check because it is the one
// probe that reads nothing out of the environment the daemon runs in — no
// socket, no config, no Cliamp — and giving it to check would hand every
// existing caller of check a parameter none of them use.
//
// Unlike the journal line, this report does not latch. A diagnostic answers the
// question it was just asked, and one that stayed silent because it had already
// said something would be worse than one that said it could not answer.
func reportRelease(ctx context.Context, check releaseChecker, out io.Writer) {
	tag, err := check.Latest(ctx)
	switch {
	case err != nil:
		reportLine(out, "warn", "release", fmt.Sprintf("could not check for a newer release: %v", err))
	case version.Newer(version.Number, tag):
		reportLine(out, "warn", "release", newerReleaseWarning(tag))
	case version.Newer(tag, version.Number):
		reportLine(out, "ok", "release", fmt.Sprintf("this build is v%s, ahead of the newest release %s", version.Number, tag))
	default:
		reportLine(out, "ok", "release", fmt.Sprintf("%s is the newest release", tag))
	}
}

// checkReport is the whole report: every probe the environment answers, then the
// release check, which is answered by GitHub. It returns what check returned and
// nothing that reportRelease might produce, which is what makes the exit code
// independent of a newer release by construction rather than by care.
//
// It takes the same four injected pieces check does — the Discord client and the
// artwork resolver are doubles under test, and releases is the release lookup —
// so a test can drive the whole report without dialling Discord, Last.fm, or
// GitHub. Check is the production wiring, and it is the only caller that passes
// real ones.
func checkReport(ctx context.Context, cfg config.Config, client discordClient, resolver validator, releases releaseChecker, out io.Writer) int {
	code := check(ctx, cfg, client, resolver, out)
	reportRelease(ctx, releases, out)
	return code
}

// pluginVersion reads Cliamp's retained snapshot, when one exists, and reports
// how the plugin's release line compares to this daemon's. The running daemon
// logs the same relation, so this answers the question the warning raises
// without requiring the user to read startup logs.
//
// The relation is worded once, by version.Explain, so this path and the running
// daemon's warning cannot describe one pairing two ways.
func pluginVersion(ctx context.Context, states <-chan playback.State) (string, string) {
	timer := time.NewTimer(snapshotWait)
	defer timer.Stop()
	for {
		select {
		case state, ok := <-states:
			if !ok {
				return "warn", "Cliamp closed the subscription before sending a snapshot"
			}
			if state.PluginVersion == "" {
				return "warn", "the plugin published no version, so it predates the version report"
			}
			return relation(state.PluginVersion)
		case <-timer.C:
			return "warn", "no retained snapshot, so the plugin version is unknown"
		case <-ctx.Done():
			return "warn", "timed out waiting for a snapshot"
		}
	}
}

// relation describes how a plugin's reported release compares to this daemon's.
// The sentence itself comes from version.Explain, which is what the running
// daemon's warning is worded from too, so the log and the report cannot describe
// one pairing two ways.
//
// A minor skew warns rather than fails, exactly as the running daemon does: the
// pairing may still work, and the user may be gating a start on this exit code.
// A different major line fails, because no update to either half makes that pair
// work — the plugin has to be replaced from the daemon's line.
func relation(reported string) (string, string) {
	reported = normalize(reported)
	rel := version.Relate(reported, version.Number)
	status := "warn"
	switch rel {
	case version.Same:
		status = "ok"
	case version.Unsupported:
		status = "fail"
	}
	return status, version.Explain(rel, reported, version.Number) + relationRemedy(rel)
}

// relationRemedy names the command that replaces the half a relation says is
// behind, so the plugin line and the release line of the report name one command
// each. A matching pair names nothing: there is no job to do.
//
// The unsupported case names both flags rather than --update alone. A plugin from
// another major line may sit on the newer side, and --update refuses a target on
// a line other than the daemon's, so the combined command is the one that leaves
// a matched pair whichever half is older.
func relationRemedy(rel version.Relation) string {
	switch rel {
	case version.PluginBehind:
		return "; update the plugin with: cliamp-rpcd --update"
	case version.DaemonBehind:
		return "; update the daemon with: cliamp-rpcd --upgrade"
	case version.Unsupported:
		return "; install matching halves with: cliamp-rpcd --upgrade --update"
	default:
		return ""
	}
}

// redact shortens an application ID to a recognizable prefix. The daemon's own
// --help hides this value, and the report follows the same rule: enough to
// compare against the Discord Developer Portal, not enough to leak.
func redact(value string) string {
	const shown = 8
	if len(value) <= shown {
		return value
	}
	return value[:shown] + "..."
}
