package daemon

// This file tests the self-update sequence with every outside world replaced:
// the commands it would run, the PATH they would be found on, and the release it
// would fetch. The exact argv and the exact order are the feature, so they are
// what is asserted.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/config"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/release"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/version"
)

// recorded is one command as the sequence ran it, kept with the directory it ran
// in, because that directory is load-bearing rather than incidental.
type recorded struct {
	dir  string
	name string
	args []string
}

// recorder is the runner these tests drive: it records every command in the order
// it was asked for one, answers with an error at the call a test names, and hands
// back whatever output the test put in it. byCommand, when set, overrides that
// output for the named command, so a test can answer a help probe differently from
// an install.
type recorder struct {
	mu        sync.Mutex
	calls     []recorded
	output    []byte
	byCommand map[string][]byte
	failAt    int
	failWith  error
}

// Run records the command, answers with the output the test set, and fails when
// it is the call a test named.
func (r *recorder) Run(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, recorded{dir: dir, name: name, args: args})
	output := r.output
	if r.byCommand != nil {
		rendered := strings.Join(append([]string{name}, args...), " ")
		if specific, ok := r.byCommand[rendered]; ok {
			output = specific
		}
	}
	if r.failAt > 0 && len(r.calls) == r.failAt {
		return output, r.failWith
	}
	return output, nil
}

// commands renders each recorded call as one string, so a test can compare the
// whole sequence in one assertion.
func (r *recorder) commands() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	rendered := make([]string, 0, len(r.calls))
	for _, call := range r.calls {
		rendered = append(rendered, strings.Join(append([]string{call.name}, call.args...), " "))
	}
	return rendered
}

// dirs returns each recorded call's working directory, in the same order.
func (r *recorder) dirs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	rendered := make([]string, 0, len(r.calls))
	for _, call := range r.calls {
		rendered = append(rendered, call.dir)
	}
	return rendered
}

// count returns how many commands were run.
func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

// fakeSource is the release host these tests drive: what it would answer, and
// which questions were actually put to it. A test that expects no lookup asserts
// on asked being empty rather than trusting that none happened.
type fakeSource struct {
	latest string
	script []byte
	err    error
	asked  []string
}

// Latest answers with the newest tag, or the error the fake holds.
func (f *fakeSource) Latest(ctx context.Context) (string, error) {
	f.asked = append(f.asked, "Latest")
	if f.err != nil {
		return "", f.err
	}
	return f.latest, nil
}

// Script answers with the installer body, recording the tag it was asked for.
func (f *fakeSource) Script(ctx context.Context, tag string) ([]byte, error) {
	f.asked = append(f.asked, "Script "+tag)
	if f.err != nil {
		return nil, f.err
	}
	return f.script, nil
}

// lookups returns the questions that ask GitHub which release to install,
// excluding the installer fetch, which every run that gets as far as installing
// makes. An explicit tag is meant to skip the question, not the download.
func (f *fakeSource) lookups() []string {
	var asked []string
	for _, question := range f.asked {
		if question == "Latest" {
			asked = append(asked, question)
		}
	}
	return asked
}

// lookPathWithout answers as a PATH holding every command but the named ones.
func lookPathWithout(missing ...string) func(string) (string, error) {
	absent := make(map[string]bool, len(missing))
	for _, name := range missing {
		absent[name] = true
	}
	return func(name string) (string, error) {
		if absent[name] {
			return "", errors.New("executable file not found in $PATH")
		}
		return "/usr/bin/" + name, nil
	}
}

// harness is the whole sequence with every outside world replaced, plus the
// terminal it writes to.
type harness struct {
	deps upgradeDeps
	out  bytes.Buffer
	run  *recorder
	src  *fakeSource
}

// newHarness returns a harness whose release host and PATH are entirely under the
// test's control.
func newHarness() *harness {
	h := &harness{
		run: &recorder{failWith: errors.New("exit status 1")},
		src: &fakeSource{script: []byte("#!/bin/sh\n")},
	}
	h.deps = upgradeDeps{
		runner:   h.run,
		lookPath: lookPathWithout(),
		releases: h.src,
		player:   func(string) string { return "" },
		binary:   "/home/user/.local/bin/cliamp-rpcd",
		goos:     "linux",
	}
	return h
}

// upgrade runs the sequence and returns its exit code.
func (h *harness) upgrade(cfg config.Config) int {
	return upgrade(context.Background(), cfg, h.deps, &h.out)
}

// setBinDir makes the environment name a bin directory, which is what
// CLIAMP_RPC_BIN_DIR does in the exported commands.
func (h *harness) setBinDir(dir string) {
	h.deps.binDir = dir
}

// lineFor returns the first line of output whose first field is the named one, so
// a test can ask what a step reported without restating the column widths, which
// belong to reportLine and to nothing else.
func lineFor(output, first string) (string, bool) {
	for _, line := range strings.Split(output, "\n") {
		if fields := strings.Fields(line); len(fields) > 0 && fields[0] == first {
			return line, true
		}
	}
	return "", false
}

// One line per step, in the shape --check already uses: the step, then its
// outcome, then what it did. Nothing else — a run of this command has to be
// readable enough to be read.
func TestUpdateReportsEachStepOnOneLine(t *testing.T) {
	newRelease := "v" + newerLine(t)
	h := newHarness()
	h.src.latest = newRelease

	if code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true}); code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	for _, want := range []struct {
		step   string
		detail string
	}{
		{"daemon", "v" + version.Number + " -> " + newRelease + ", attestation and checksum verified"},
		{"plugin", "installed " + newRelease},
		{"service", "restarted cliamp-rpcd.service"},
	} {
		line, ok := lineFor(h.out.String(), want.step)
		if !ok {
			t.Fatalf("the report has no %s line:\n%s", want.step, h.out.String())
		}
		if !strings.Contains(line, want.detail) {
			t.Fatalf("%s line = %q, want it to say %q", want.step, line, want.detail)
		}
	}
}

// The install carries --yes, so the approval is taken as given and the trust
// Cliamp recorded is the only record of what was approved. It is kept rather than
// dropped, one fact per line, under the step that recorded it.
//
// Each fact is indented to the column where the step's own detail begins, which is
// read off the step's line rather than restated here so that the two cannot drift.
func TestUpdateKeepsTheTrustCliampRecorded(t *testing.T) {
	newRelease := "v" + newerLine(t)
	installOutput := fmt.Sprintf(`Trying https://github.com/fazaimron27/cliamp-plugin-discord-rpc...
Source: https://github.com/fazaimron27/cliamp-plugin-discord-rpc@%s
SHA-256: 9944bf32a0d5f1c0f2a13c3f0f4a2a2a1f0e9d8c7b6a59483726150413243546
Declared permissions: none
Implicit access: unrestricted reads; allowlisted writes; public HTTP
Installed discord-rpc → /home/user/.config/cliamp/plugins/discord-rpc
`, newRelease)
	h := newHarness()
	h.src.latest = newRelease
	h.run.output = []byte(installOutput)

	if code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true}); code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	step, ok := lineFor(h.out.String(), "plugin")
	if !ok {
		t.Fatalf("the report has no plugin line:\n%s", h.out.String())
	}
	column := strings.Index(step, "installed "+newRelease)
	if column < 0 {
		t.Fatalf("the plugin line does not report the install: %q", step)
	}
	for _, want := range []struct {
		fact  string
		value string
	}{
		{"source", "https://github.com/fazaimron27/cliamp-plugin-discord-rpc@" + newRelease},
		{"sha256", "9944bf32a0d5f1c0f2a13c3f0f4a2a2a1f0e9d8c7b6a59483726150413243546"},
		{"permissions", "none"},
		{"access", "unrestricted reads; allowlisted writes; public HTTP"},
	} {
		line, ok := lineFor(h.out.String(), want.fact)
		if !ok {
			t.Fatalf("the report omits %s:\n%s", want.fact, h.out.String())
		}
		if !strings.HasPrefix(line, strings.Repeat(" ", column)) {
			t.Fatalf("%s line = %q, want it indented to column %d under the step", want.fact, line, column)
		}
		if !strings.Contains(line, want.value) {
			t.Fatalf("%s line = %q, want it to say %q", want.fact, line, want.value)
		}
	}
}

// A child that fails is replayed in its own words. Capturing is what makes a
// quiet success possible; it must not make a failure quiet as well.
func TestUpdateReplaysTheOutputOfAFailedCommand(t *testing.T) {
	h := newHarness()
	h.src.latest = "v" + newerLine(t)
	h.run.output = []byte("curl: (7) Failed to connect to github.com port 443\n")
	h.run.failAt = 1

	if code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true}); code == 0 {
		t.Fatalf("exit code = 0 after a failed install:\n%s", h.out.String())
	}
	if !strings.Contains(h.out.String(), "curl: (7) Failed to connect to github.com port 443") {
		t.Fatalf("the failure was not reported in the command's own words:\n%s", h.out.String())
	}
	line, ok := lineFor(h.out.String(), "daemon")
	if !ok || !strings.Contains(line, "fail") {
		t.Fatalf("the failed step has no failing line:\n%s", h.out.String())
	}
}

// A child is free to stop mid-line — curl's progress meter ends without a
// newline — so a replay that just appended the bytes would leave this program's
// next line glued to the end of the command's last one.
func TestUpdateKeepsAReplayedFailureOnItsOwnLine(t *testing.T) {
	h := newHarness()
	h.src.latest = "v" + newerLine(t)
	h.run.output = []byte("  % Total    % Received % Xferd")
	h.run.failAt = 1

	if code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true}); code == 0 {
		t.Fatalf("exit code = 0 after a failed install:\n%s", h.out.String())
	}
	if !strings.Contains(h.out.String(), "Xferd\n") {
		t.Fatalf("the replayed output was not closed off before the next line:\n%s", h.out.String())
	}
}

// A child that succeeds has its output dropped. That is the point of capturing:
// the two progress meters, the attestation dump, and the installer's advice for a
// first-time install are noise around an answer that is one line.
func TestUpdateDropsTheOutputOfASuccessfulCommand(t *testing.T) {
	h := newHarness()
	h.src.latest = "v" + newerLine(t)
	h.run.output = []byte("  % Total    % Received % Xferd  Average Speed   Time\n100   5568  100   5568    0     0  12687      0\n")

	if code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true}); code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	if strings.Contains(h.out.String(), "Xferd") {
		t.Fatalf("a successful command's output reached the report:\n%s", h.out.String())
	}
}

// The installer runs in a directory holding the script and nothing else, with the
// tag and the bin directory named on its command line. That directory is the
// whole design: install.sh installs what sits beside it without verifying
// anything, so the script must be run where nothing sits beside it.
func TestUpdateInstallsTheDaemonHalf(t *testing.T) {
	newRelease := "v" + newerLine(t)
	h := newHarness()
	h.deps.binDir = "/home/user/.local/bin"
	h.src.latest = newRelease

	code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true})

	if code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	want := "sh " + filepath.Join(h.run.dirs()[0], "install.sh") + " --version " + newRelease + " --bin-dir /home/user/.local/bin"
	if got := h.run.commands(); got[0] != want {
		t.Fatalf("commands = %v, want the installer first: %s", got, want)
	}
	if h.run.dirs()[0] == "" {
		t.Fatal("the installer ran with no working directory, so it could have found a binary beside it")
	}
	if !strings.Contains(h.out.String(), "installing "+newRelease+" into /home/user/.local/bin") {
		t.Fatalf("output does not name the directory it is installing into:\n%s", h.out.String())
	}
	if !strings.Contains(h.out.String(), "v"+version.Number+" -> "+newRelease+", attestation and checksum verified") {
		t.Fatalf("output omits the update:\n%s", h.out.String())
	}
}

// The running binary's own directory is the default, so a user who put the daemon
// somewhere else has that copy replaced rather than a second one installed into
// the documented location.
func TestUpdateInstallsIntoTheRunningBinarysDirectory(t *testing.T) {
	newRelease := "v" + newerLine(t)
	h := newHarness()
	h.src.latest = newRelease

	h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true})

	want := "sh " + filepath.Join(h.run.dirs()[0], "install.sh") + " --version " + newRelease + " --bin-dir /home/user/.local/bin"
	if got := h.run.commands(); got[0] != want {
		t.Fatalf("commands = %v, want %s", got, want)
	}
}

// The environment variable wins over the running binary's directory, matching
// install.sh's own precedence.
func TestUpdateHonorsTheBinDirOverride(t *testing.T) {
	newRelease := "v" + newerLine(t)
	h := newHarness()
	h.setBinDir("/opt/cliamp/bin")
	h.src.latest = newRelease

	h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true})

	want := "sh " + filepath.Join(h.run.dirs()[0], "install.sh") + " --version " + newRelease + " --bin-dir /opt/cliamp/bin"
	if got := h.run.commands(); got[0] != want {
		t.Fatalf("commands = %v, want %s", got, want)
	}
}

// The common case rather than an edge one: version.Number is the last released
// version, so every build off main between releases takes this path. Nothing is
// fetched and nothing is installed.
func TestUpgradeDoesNothingWhenThisIsAlreadyTheNewestRelease(t *testing.T) {
	h := newHarness()
	h.src.latest = "v" + version.Number

	code := h.upgrade(config.Config{ShowUpgrade: true})

	if code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	if h.run.count() != 0 {
		t.Fatalf("commands = %v, want none", h.run.commands())
	}
	if !strings.Contains(h.out.String(), "is already the newest release") {
		t.Fatalf("output does not say the release is current:\n%s", h.out.String())
	}
}

// The derivation can see a tag older than this daemon when the running binary is
// newer than anything published — a local build, or a release withdrawn since.
// The answer is the same no-op as the equal case, and a success rather than the
// refusal an older explicit tag gets: the user asked for no particular release,
// so there is no request to refuse, and a machine ahead of the release list has
// nothing to do.
func TestUpgradeDoesNothingWhenTheNewestReleaseIsOlderThanThisOne(t *testing.T) {
	h := newHarness()
	h.src.latest = "v1.10.1"

	code := h.upgrade(config.Config{ShowUpgrade: true})

	if code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	if h.run.count() != 0 {
		t.Fatalf("commands = %v, want none", h.run.commands())
	}
	if !strings.Contains(h.out.String(), "is already the newest release") {
		t.Fatalf("output does not say the release is current:\n%s", h.out.String())
	}
}

// An explicit tag is obeyed without asking GitHub anything: naming the release is
// the answer to the question the derivation would ask. A bare version is the same
// request — version.Normalize drops the "v" and install.sh is handed the "v" back,
// because it refuses a version without one.
func TestUpdateObeysAnExplicitTagWithoutAsking(t *testing.T) {
	newRelease := "v" + newerLine(t)
	newReleaseBare := newerLine(t)
	for _, given := range []string{newRelease, newReleaseBare, " " + newRelease + " "} {
		t.Run(given, func(t *testing.T) {
			h := newHarness()
			h.src.latest = "v9.9.9"

			code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true, ReleaseTag: given})

			if code != 0 {
				t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
			}
			if len(h.src.lookups()) != 0 {
				t.Fatalf("the release host was asked %v, want no lookup", h.src.lookups())
			}
			want := "sh " + filepath.Join(h.run.dirs()[0], "install.sh") + " --version " + newRelease + " --bin-dir /home/user/.local/bin"
			if got := h.run.commands(); got[0] != want {
				t.Fatalf("commands = %v, want %s", got, want)
			}
		})
	}
}

// Reinstalling the running release is a request this command can serve, and it is
// the one the no-op message names. It is the boundary the older-tag refusal must
// not cross: "not newer" is refused, "not older" is not, and the two differ by
// exactly this case.
func TestUpdateReinstallsTheRunningRelease(t *testing.T) {
	h := newHarness()
	h.src.latest = "v9.9.9"

	code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true, ReleaseTag: "v" + version.Number})

	if code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	want := "sh " + filepath.Join(h.run.dirs()[0], "install.sh") + " --version v" + version.Number + " --bin-dir /home/user/.local/bin"
	if got := h.run.commands(); got[0] != want {
		t.Fatalf("commands = %v, want %s", got, want)
	}
}

// A tag older than the running release is refused rather than installed: this
// command goes forward only, and the refusal is answered before anything is
// fetched or run. PATH is deliberately broken here as well, so the refusal is
// known to come from the tag check, which runs first, and not from the preflight
// that follows it.
func TestUpdateRefusesAnExplicitTagOlderThanTheRunningRelease(t *testing.T) {
	h := newHarness()
	h.deps.lookPath = lookPathWithout("gh")

	code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true, ReleaseTag: "v1.10.1"})

	if code == 0 {
		t.Fatalf("exit code = 0 for a tag older than the running release:\n%s", h.out.String())
	}
	if len(h.src.asked) != 0 || h.run.count() != 0 {
		t.Fatalf("an older tag reached %v and ran %v", h.src.asked, h.run.commands())
	}
	if !strings.Contains(h.out.String(), "v1.10.1 is older than the running v"+version.Number) {
		t.Fatalf("output does not explain the refusal:\n%s", h.out.String())
	}
	if strings.Contains(h.out.String(), "required command not found") {
		t.Fatalf("the tag was checked after the preflight:\n%s", h.out.String())
	}
}

// A tag that names no release is refused before anything is asked or run, so the
// answer is immediate rather than a failed download two steps later. PATH is
// deliberately broken here as well: the refusal must come from the tag check,
// which runs first, and not from the preflight that follows it.
func TestUpdateRefusesATagThatIsNotARelease(t *testing.T) {
	h := newHarness()
	h.deps.lookPath = lookPathWithout("gh")

	code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true, ReleaseTag: "nightly"})

	if code == 0 {
		t.Fatalf("exit code = 0 for a tag that is not a release:\n%s", h.out.String())
	}
	if len(h.src.asked) != 0 || h.run.count() != 0 {
		t.Fatalf("a bad tag reached %v and ran %v", h.src.asked, h.run.commands())
	}
	if !strings.Contains(h.out.String(), "not a release tag: nightly") {
		t.Fatalf("output does not name the tag:\n%s", h.out.String())
	}
	if strings.Contains(h.out.String(), "required command not found") {
		t.Fatalf("the tag was checked after the preflight:\n%s", h.out.String())
	}
}

// The tools are checked before the first request, so a missing one is one
// sentence naming it rather than curl failing from inside a child process.
func TestUpdateRefusesBeforeAskingWhenAToolIsMissing(t *testing.T) {
	for _, missing := range []string{"sh", "curl", "gh", "install"} {
		t.Run(missing, func(t *testing.T) {
			h := newHarness()
			h.deps.lookPath = lookPathWithout(missing)

			code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true})

			if code == 0 {
				t.Fatalf("exit code = 0 without %s:\n%s", missing, h.out.String())
			}
			if len(h.src.asked) != 0 || h.run.count() != 0 {
				t.Fatalf("a missing tool still reached %v and ran %v", h.src.asked, h.run.commands())
			}
			if !strings.Contains(h.out.String(), "required command not found: "+missing) {
				t.Fatalf("output does not name %s:\n%s", missing, h.out.String())
			}
		})
	}
}

// The Windows installer is a PowerShell 7 script, so the command is pwsh with a
// per-process execution-policy bypass rather than sh. The tag and directory use
// the flag style install.ps1 parses, and the script is still run from an empty
// temporary directory so its download branch is the one that runs.
func TestUpdateRunsTheWindowsInstallerWithPowerShellSeven(t *testing.T) {
	newRelease := "v" + newerLine(t)
	h := newHarness()
	h.deps.goos = "windows"
	h.src.latest = newRelease

	if code := h.upgrade(config.Config{ShowUpgrade: true}); code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	want := "pwsh -NoProfile -NonInteractive -ExecutionPolicy Bypass -File " +
		filepath.Join(h.run.dirs()[0], "install.ps1") +
		" -Version " + newRelease + " -BinDir /home/user/.local/bin"
	if got := h.run.commands()[0]; got != want {
		t.Fatalf("installer command = %q, want %q", got, want)
	}
}

// Windows PowerShell 5.1 is on every supported Windows, and the installer refuses
// to start under it, so its presence must not satisfy the requirement.
func TestUpdateRefusesWindowsPowerShellWithoutPowerShellSeven(t *testing.T) {
	newRelease := "v" + newerLine(t)
	h := newHarness()
	h.deps.goos = "windows"
	h.src.latest = newRelease
	h.deps.lookPath = func(name string) (string, error) {
		if name == "pwsh" {
			return "", errors.New("executable file not found in $PATH")
		}
		return "/usr/bin/" + name, nil
	}

	code := h.upgrade(config.Config{ShowUpgrade: true})

	if code == 0 {
		t.Fatalf("exit code = 0 with only Windows PowerShell:\n%s", h.out.String())
	}
	if len(h.src.asked) != 0 || h.run.count() != 0 {
		t.Fatalf("a missing pwsh still reached %v and ran %v", h.src.asked, h.run.commands())
	}
	if !strings.Contains(h.out.String(), "required command not found: pwsh") {
		t.Fatalf("output does not name pwsh:\n%s", h.out.String())
	}
}

// A Windows run without pwsh is refused before the release is asked for, so the
// sentence names the one thing the user has to install.
func TestUpdateRefusesWithoutPowerShellSeven(t *testing.T) {
	h := newHarness()
	h.deps.goos = "windows"
	h.deps.lookPath = lookPathWithout("pwsh")

	code := h.upgrade(config.Config{ShowUpgrade: true})

	if code == 0 {
		t.Fatalf("exit code = 0 without PowerShell 7:\n%s", h.out.String())
	}
	if len(h.src.asked) != 0 || h.run.count() != 0 {
		t.Fatalf("a missing pwsh still reached %v and ran %v", h.src.asked, h.run.commands())
	}
	if !strings.Contains(h.out.String(), "required command not found: pwsh") {
		t.Fatalf("output does not name pwsh:\n%s", h.out.String())
	}
}

// The Windows tool list is PowerShell 7 and gh, not the Unix commands the shell
// installer needs, so a Windows machine is not refused for lacking tar or
// sha256sum.
func TestUpdateChecksOnlyTheWindowsTools(t *testing.T) {
	h := newHarness()
	h.deps.goos = "windows"
	h.deps.lookPath = lookPathWithout("gh")

	code := h.upgrade(config.Config{ShowUpgrade: true})

	if code == 0 {
		t.Fatalf("exit code = 0 without gh:\n%s", h.out.String())
	}
	if !strings.Contains(h.out.String(), "required command not found: gh") {
		t.Fatalf("output does not name gh:\n%s", h.out.String())
	}
}

// The macOS installer verifies the checksum with shasum, which is the BSD name
// its base system has, so a Mac is refused for lacking that and not for lacking
// the GNU sha256sum it never had.
func TestUpdateChecksTheDarwinTools(t *testing.T) {
	h := newHarness()
	h.deps.goos = "darwin"
	h.deps.lookPath = lookPathWithout("shasum")

	code := h.upgrade(config.Config{ShowUpgrade: true})

	if code == 0 {
		t.Fatalf("exit code = 0 without shasum:\n%s", h.out.String())
	}
	if !strings.Contains(h.out.String(), "required command not found: shasum") {
		t.Fatalf("output does not name shasum:\n%s", h.out.String())
	}
}

// A release host that cannot answer, and one whose installer for the tag does not
// exist, both stop the run before a child process exists. The two are different
// requests reached by different paths, so they are two cases: the first never gets
// a tag to install, and the second fails after the tag is known.
func TestUpdateStopsWhenTheReleaseCannotBeFetched(t *testing.T) {
	newRelease := "v" + newerLine(t)
	tests := []struct {
		name string
		cfg  config.Config
	}{
		{"the newest release cannot be looked up", config.Config{ShowUpgrade: true, ShowUpdate: true}},
		{"the installer cannot be fetched", config.Config{ShowUpgrade: true, ShowUpdate: true, ReleaseTag: newRelease}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness()
			h.src.err = errors.New("installer download failed")

			code := h.upgrade(test.cfg)

			if code == 0 {
				t.Fatalf("exit code = 0 for an unreachable release:\n%s", h.out.String())
			}
			if h.run.count() != 0 {
				t.Fatalf("commands = %v, want none", h.run.commands())
			}
		})
	}
}

// A failed install stops the run and installs nothing more: install.sh verifies
// before it writes, so a refusal leaves the previous binary where it was. This is
// also what a read-only $HOME produces when --update is run from inside the unit.
func TestUpdateStopsWhenTheInstallerFails(t *testing.T) {
	h := newHarness()
	h.src.latest = "v" + newerLine(t)
	h.run.failAt = 1

	code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true})

	if code == 0 {
		t.Fatalf("exit code = 0 after a failed install:\n%s", h.out.String())
	}
	if h.run.count() != 1 {
		t.Fatalf("commands = %v, want the installer alone", h.run.commands())
	}
	if line, ok := lineFor(h.out.String(), "daemon"); ok && strings.Contains(line, "ok") {
		t.Fatalf("a failed install was reported as an update: %q", line)
	}
}

// A release moves both halves, so one command leaves a matched pair rather than
// the mismatch this project's version check exists to warn about. The plugin is
// installed before the daemon is restarted, so the restarted daemon never comes
// up against a half-updated pair.
//
// The installed plugin is removed first, and there is no separate trust step:
// cliamp's install refuses a plugin that is already there, and records the trust
// itself once the user approves its prompt.
func TestUpdateDrivesThePluginHalfAndTheRestart(t *testing.T) {
	newRelease := "v" + newerLine(t)
	h := newHarness()
	h.src.latest = newRelease

	code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true})

	if code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	want := []string{
		"sh " + filepath.Join(h.run.dirs()[0], "install.sh") + " --version " + newRelease + " --bin-dir /home/user/.local/bin",
		"cliamp plugins remove discord-rpc",
		"cliamp plugins install " + release.Repository + "@" + newRelease + " --yes",
		"systemctl --user try-restart cliamp-rpcd.service",
	}
	got := h.run.commands()
	if len(got) != len(want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("command %d = %q, want %q", index, got[index], want[index])
		}
	}
	for _, line := range []string{
		"v" + version.Number + " -> " + newRelease + ", attestation and checksum verified",
		"installed " + newRelease,
		"restarted cliamp-rpcd.service",
	} {
		if !strings.Contains(h.out.String(), line) {
			t.Fatalf("output omits %q:\n%s", line, h.out.String())
		}
	}
}

// The plugin half must be installed by the Cliamp that owns the socket, not by
// whichever binary PATH resolves. A machine can run a Cliamp 3 build while the
// released 2.5 binary is still first on PATH, and the two lines install
// different plugin formats. Using PATH there could update a plugin the running
// player does not load, leaving the wasm it reads at its old version.
func TestUpdateInstallsThePluginWithTheRunningPlayer(t *testing.T) {
	newRelease := "v" + newerLine(t)
	h := newHarness()
	h.src.latest = newRelease
	h.deps.lookPath = lookPathWithout("cliamp")
	socket := "/home/user/.config/cliamp/cliamp.sock"
	player := "/home/user/src/cliamp/cliamp"
	h.deps.player = func(got string) string {
		if got != socket {
			t.Errorf("player socket = %q, want the configured %q", got, socket)
		}
		return player
	}

	code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true, CliampSocket: socket})

	if code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	want := []string{
		"sh " + filepath.Join(h.run.dirs()[0], "install.sh") + " --version " + newRelease + " --bin-dir /home/user/.local/bin",
		player + " plugins remove discord-rpc",
		player + " plugins install " + release.Repository + "@" + newRelease + " --yes",
		player + " plugins reload discord-rpc",
		"systemctl --user try-restart cliamp-rpcd.service",
	}
	got := h.run.commands()
	if len(got) != len(want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("command %d = %q, want %q", index, got[index], want[index])
		}
	}
}

// A stopped player leaves no pid file, so the ordinary fallback remains: use the
// cliamp on PATH. That is also the only path a Cliamp 2.x machine can take when
// no player is running.
func TestUpdateFallsBackToThePATHPlayerWhenNoneIsRunning(t *testing.T) {
	newRelease := "v" + newerLine(t)
	h := newHarness()
	h.src.latest = newRelease

	code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true})

	if code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	want := []string{
		"cliamp plugins remove discord-rpc",
		"cliamp plugins install " + release.Repository + "@" + newRelease + " --yes",
	}
	got := make([]string, 0, 2)
	for _, command := range h.run.commands() {
		if strings.Contains(command, " plugins ") {
			got = append(got, command)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("plugin commands = %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("plugin command %d = %q, want %q", index, got[index], want[index])
		}
	}
	for _, command := range h.run.commands() {
		if strings.Contains(command, "plugins reload") {
			t.Fatalf("the PATH fallback reloaded a player that is not running: %q", command)
		}
	}
}

// A reload failure is not an install failure: the new module is already on disk.
// When the running player offers a reload command, keeping the old code is
// reported so the user can restart it, and the update still succeeds and
// restarts the service.
func TestUpdateSucceedsWhenTheRunningPlayerCannotReload(t *testing.T) {
	newRelease := "v" + newerLine(t)
	h := newHarness()
	h.src.latest = newRelease
	player := "/home/user/src/cliamp/cliamp"
	h.deps.player = func(string) string { return player }
	h.run.failAt = 4
	h.run.byCommand = map[string][]byte{
		player + " plugins --help": []byte("COMMANDS:\n   reload       reload approved code for active plugins\n"),
	}

	code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true, CliampSocket: "/home/user/.config/cliamp/cliamp.sock"})

	if code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	if !strings.Contains(h.out.String(), "installed "+newRelease) {
		t.Fatalf("the report lost the successful install:\n%s", h.out.String())
	}
	if !strings.Contains(h.out.String(), "did not reload") {
		t.Fatalf("the failed reload was not reported:\n%s", h.out.String())
	}
	got := h.run.commands()
	if last := got[len(got)-1]; last != "systemctl --user try-restart cliamp-rpcd.service" {
		t.Fatalf("last command = %q, want the restart", last)
	}
}

// Cliamp 2.x writes the same socket pid as 3.x, so a resolved player is not by
// itself evidence that a reload is possible. Its plugins command has no reload
// subcommand, and asking it to reload fails with "No help topic". That is the
// version of the player, not a failed update: the plugin was installed and the
// player loads it with the rest of its code, so there is nothing to warn about.
func TestUpdateDoesNotWarnWhenTheRunningPlayerHasNoReload(t *testing.T) {
	newRelease := "v" + newerLine(t)
	h := newHarness()
	h.src.latest = newRelease
	player := "/home/user/.local/bin/cliamp"
	h.deps.player = func(string) string { return player }
	h.run.failAt = 4
	h.run.byCommand = map[string][]byte{
		player + " plugins --help": []byte("NAME:\n   cliamp plugins - manage plugins\n\nCOMMANDS:\n   install      install a plugin\n   remove       remove a plugin\n"),
	}

	code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true, CliampSocket: "/home/user/.config/cliamp/cliamp.sock"})

	if code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	if strings.Contains(h.out.String(), "did not reload") {
		t.Fatalf("a player without reload was warned about:\n%s", h.out.String())
	}
	got := h.run.commands()
	asked := false
	for _, command := range got {
		if command == player+" plugins --help" {
			asked = true
		}
	}
	if !asked {
		t.Fatalf("commands = %v, want the help probe", got)
	}
	if last := got[len(got)-1]; last != "systemctl --user try-restart cliamp-rpcd.service" {
		t.Fatalf("last command = %q, want the restart", last)
	}
}

// runningPlayer reads the pid Cliamp writes beside its socket and resolves that
// process's executable. The test's own process stands in for the player, because
// a live pid is the only property the resolver reads.
func TestRunningPlayerResolvesTheSocketPID(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(dir, "cliamp.sock")
	if err := os.WriteFile(socket+".pid", []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got := runningPlayer(socket)
	want, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("runningPlayer() = %q, want %q", got, want)
	}
}

// A missing, malformed, or stale pid file is the ordinary stopped-player case.
// The caller must fall back to PATH rather than run a process that is no longer
// there or guess at one.
func TestRunningPlayerReportsNoLivePlayer(t *testing.T) {
	tests := []struct {
		name string
		pid  string
	}{
		{"no pid file", ""},
		{"a pid that is not a number", "not-a-pid"},
		{"a pid that does not exist", "999999999"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			socket := filepath.Join(dir, "cliamp.sock")
			if test.pid != "" {
				if err := os.WriteFile(socket+".pid", []byte(test.pid), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := runningPlayer(socket); got != "" {
				t.Fatalf("runningPlayer() = %q, want no player", got)
			}
		})
	}
	if got := runningPlayer(""); got != "" {
		t.Fatalf("runningPlayer(\"\") = %q, want no player", got)
	}
}

// install.sh leaves the unit installed, disabled, and stopped, and a plain
// restart would start it for someone who deliberately runs the daemon in a
// terminal — possibly while that foreground daemon holds the socket.
func TestUpdateUsesTryRestart(t *testing.T) {
	h := newHarness()
	h.src.latest = "v" + newerLine(t)

	h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true})

	restartCommand := h.run.commands()[3]
	if restartCommand != "systemctl --user try-restart cliamp-rpcd.service" {
		t.Fatalf("restart command = %q, want try-restart", restartCommand)
	}
}

// A missing cliamp leaves the daemon half installed and the pair mismatched, so
// the run is not a success: it names both commands for the user to run, and it
// stops before the restart rather than bringing the new daemon up against the
// plugin it no longer matches.
func TestUpdateReportsAMissingCliampAndFails(t *testing.T) {
	newRelease := "v" + newerLine(t)
	h := newHarness()
	h.src.latest = newRelease
	h.deps.lookPath = lookPathWithout("cliamp")

	code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true})

	if code == 0 {
		t.Fatalf("exit code = 0 with no plugin half installed:\n%s", h.out.String())
	}
	if got := h.run.commands(); len(got) != 1 {
		t.Fatalf("commands = %v, want the installer alone", got)
	}
	for _, want := range []string{
		"cliamp plugins remove discord-rpc",
		"cliamp plugins install " + release.Repository + "@" + newRelease,
	} {
		if !strings.Contains(h.out.String(), want) {
			t.Fatalf("output omits %q:\n%s", want, h.out.String())
		}
	}
	if strings.Contains(h.out.String(), "plugins trust") {
		t.Fatalf("output names a separate trust step:\n%s", h.out.String())
	}
}

// A restart that cannot be run is a warning and nothing more. try-restart cannot
// tell "nothing was running" from "restarted", and a machine with no systemd at
// all is doing nothing wrong, so the two halves that were installed stay a
// success.
func TestUpdateWarnsButSucceedsWhenTheRestartCannotRun(t *testing.T) {
	newRelease := "v" + newerLine(t)
	tests := []struct {
		name     string
		lookPath func(string) (string, error)
		failAt   int
	}{
		{"no systemctl on PATH", lookPathWithout("systemctl"), 0},
		{"systemctl refused", lookPathWithout(), 4},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness()
			h.src.latest = newRelease
			h.deps.lookPath = test.lookPath
			h.run.failAt = test.failAt

			code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true})

			if code != 0 {
				t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
			}
			if !strings.Contains(h.out.String(), "cliamp-rpcd.service was not restarted") {
				t.Fatalf("output does not warn about the restart:\n%s", h.out.String())
			}
		})
	}
}

// Every step stops the sequence: a failure at one leaves every later step
// untouched, so a half-updated machine is never left mid-sequence by this
// program.
func TestUpdateStopsAtTheFirstFailedStep(t *testing.T) {
	newRelease := "v" + newerLine(t)
	tests := []struct {
		name    string
		failAt  int
		want    int
		omitted string
	}{
		{"the installer", 1, 1, "installed " + newRelease},
		{"the plugin install", 3, 1, "restarted cliamp-rpcd.service"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness()
			h.src.latest = newRelease
			h.run.failAt = test.failAt

			code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true})

			if code == 0 {
				t.Fatalf("exit code = 0 after %s failed:\n%s", test.name, h.out.String())
			}
			if h.run.count() != test.failAt {
				t.Fatalf("commands = %v, want %d of them", h.run.commands(), test.failAt)
			}
			if strings.Contains(h.out.String(), test.omitted) {
				t.Fatalf("output claims %q after %s failed:\n%s", test.omitted, test.name, h.out.String())
			}
		})
	}
}

// A failed plugin install is reported with the command that finishes the job by
// hand. That command needs no removal of its own: the old copy was taken away
// before the install was attempted.
func TestUpdateNamesTheInstallCommandWhenThePluginInstallFails(t *testing.T) {
	newRelease := "v" + newerLine(t)
	h := newHarness()
	h.src.latest = newRelease
	h.run.failAt = 3

	h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true})

	want := "Run: cliamp plugins install " + release.Repository + "@" + newRelease
	if !strings.Contains(h.out.String(), want) {
		t.Fatalf("output omits %q:\n%s", want, h.out.String())
	}
}

// Removing the old plugin is best effort. Install is the step that has to
// succeed, and on a machine with no plugin the removal fails for the ordinary
// reason that there is nothing to remove — which is not a failure of the update.
func TestUpdateInstallsThePluginEvenWhenTheRemovalFails(t *testing.T) {
	newRelease := "v" + newerLine(t)
	h := newHarness()
	h.src.latest = newRelease
	h.run.failAt = 2

	code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true})

	if code != 0 {
		t.Fatalf("exit code = %d after a failed removal, want 0:\n%s", code, h.out.String())
	}
	if h.run.count() != 4 {
		t.Fatalf("commands = %v, want all four", h.run.commands())
	}
	for _, line := range []string{"installed " + newRelease, "restarted cliamp-rpcd.service"} {
		if !strings.Contains(h.out.String(), line) {
			t.Fatalf("output omits %q:\n%s", line, h.out.String())
		}
	}
}

// The install carries --yes on every platform. Trust is approved for the user
// rather than asked of them, so an unattended update never blocks on a prompt —
// and there is one behavior to get right instead of one per operating system.
func TestUpdateAlwaysApprovesThePluginTrust(t *testing.T) {
	newRelease := "v" + newerLine(t)
	h := newHarness()
	h.src.latest = newRelease

	code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true})

	if code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	want := "cliamp plugins install " + release.Repository + "@" + newRelease + " --yes"
	if got := h.run.commands()[2]; got != want {
		t.Fatalf("command 3 = %q, want %q", got, want)
	}
}

// The stub installer writes down where it was run from, what it was called as,
// and what it was passed. It is the evidence the assertions below read.
const stubInstaller = `#!/bin/sh
{
  pwd
  printf '%s\n' "$0"
  printf '%s\n' "$*"
  ls -A
} > "$EVIDENCE"
`

// The one claim a fake runner cannot make: that the fetched installer runs, in a
// directory holding the script and nothing else. install.sh installs what sits
// beside it without verifying anything, so the second half of that is the whole
// design — and it depends on the script's own path as well as the child's working
// directory, which is why both are asserted.
//
// cliamp and systemctl are deliberately absent from PATH: neither half of the
// rest of the sequence should run a real command from a test.
func TestUpdateRunsTheInstallerAloneInItsOwnDirectory(t *testing.T) {
	newRelease := "v" + newerLine(t)
	evidence := filepath.Join(t.TempDir(), "evidence")
	t.Setenv("EVIDENCE", evidence)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, stubInstaller)
	}))
	defer server.Close()

	h := newHarness()
	h.deps.releases = release.New(release.WithRawURL(server.URL))
	h.deps.runner = execRunner{}
	h.deps.lookPath = lookPathWithout("cliamp", "systemctl")

	h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true, ReleaseTag: newRelease})

	body, err := os.ReadFile(evidence)
	if err != nil {
		t.Fatalf("the installer did not run: %v\n%s", err, h.out.String())
	}
	lines := strings.Split(strings.TrimRight(string(body), "\n"), "\n")
	if len(lines) < 4 {
		t.Fatalf("the installer recorded %q, want a directory, a path, arguments, and a listing", lines)
	}
	directory, calledAs, arguments := lines[0], lines[1], lines[2]
	if filepath.Dir(calledAs) != directory {
		t.Fatalf("the installer was run as %q from %q, want the script inside the directory it ran in", calledAs, directory)
	}
	if arguments != "--version "+newRelease+" --bin-dir /home/user/.local/bin" {
		t.Fatalf("arguments = %q", arguments)
	}
	if listing := strings.Join(lines[3:], "\n"); listing != "install.sh" {
		t.Fatalf("the installer's directory holds %q, want the script alone", listing)
	}
	if strings.HasPrefix(directory, "/home/user") {
		t.Fatalf("the installer ran in %q, want a temporary directory", directory)
	}
}

// The other claim a fake runner cannot make: that the real one hands back what
// the child wrote. Every other test in this file replaces the runner, so nothing
// else here exercises the capture at all — and a capture that returned an empty
// slice would leave all of them passing while the update went silent.
func TestExecRunnerHandsBackWhatTheChildWrote(t *testing.T) {
	ctx := context.Background()

	output, err := execRunner{}.Run(ctx, "", "sh", "-c", "printf out; printf err >&2")

	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := string(output); got != "outerr" {
		t.Fatalf("captured %q, want both streams in the order the child wrote them", got)
	}
}

// A child must die with the context rather than outliving the terminal that
// started it, which is what Ctrl-C during an update is.
func TestExecRunnerRefusesACancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := execRunner{}.Run(ctx, "", "sh", "-c", "true")
	if err == nil {
		t.Fatal("a cancelled context started a child process")
	}
}

// --upgrade is the daemon half on its own. The plugin needs a running player
// and a trust approval the daemon install does not, so it is a separate
// command rather than an implicit second step.
func TestUpgradeInstallsDaemonWithoutPlugin(t *testing.T) {
	newRelease := "v" + newerLine(t)
	h := newHarness()
	h.src.latest = newRelease

	if code := h.upgrade(config.Config{ShowUpgrade: true}); code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	for _, command := range h.run.commands() {
		if strings.Contains(command, "plugins") {
			t.Fatalf("--upgrade ran a plugin command: %s", command)
		}
	}
	if _, ok := lineFor(h.out.String(), "plugin"); ok {
		t.Fatalf("--upgrade reported a plugin step:\n%s", h.out.String())
	}
	if _, ok := lineFor(h.out.String(), "daemon"); !ok {
		t.Fatalf("--upgrade did not report the daemon step:\n%s", h.out.String())
	}
	service, ok := lineFor(h.out.String(), "service")
	if !ok || !strings.Contains(service, "restarted") {
		t.Fatalf("--upgrade did not restart the service:\n%s", h.out.String())
	}
}

// --update is the plugin half on its own. It never fetches or runs install.sh:
// replacing the daemon binary is --upgrade's job, and the plugin needs a running
// player and a trust approval the daemon install does not.
func TestUpdateInstallsPluginOnly(t *testing.T) {
	newRelease := patchAheadLine(t)
	h := newHarness()
	h.src.latest = newRelease

	if code := h.upgrade(config.Config{ShowUpdate: true}); code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	want := []string{
		"cliamp plugins remove discord-rpc",
		"cliamp plugins install " + release.Repository + "@" + newRelease + " --yes",
	}
	got := h.run.commands()
	if len(got) != len(want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("command %d = %q, want %q", index, got[index], want[index])
		}
	}
	for _, command := range got {
		if strings.Contains(command, "install.sh") {
			t.Fatalf("--update ran the daemon installer: %s", command)
		}
	}
	if _, ok := lineFor(h.out.String(), "daemon"); ok {
		t.Fatalf("--update reported a daemon step:\n%s", h.out.String())
	}
	if _, ok := lineFor(h.out.String(), "service"); ok {
		t.Fatalf("--update reported a service step:\n%s", h.out.String())
	}
}

// A plugin-only update cannot cross a release line: the running daemon would be
// paired with a plugin it cannot use, which is the mismatch --check exists to
// report. The refusal names the combined command as the remedy and happens
// before anything is fetched or run.
//
// A named tag refuses without any request, since the line is already known. A
// target derived from GitHub needs the lookup that reveals the line, but must
// still stop before a download: only the tag is asked for, never the installer.
func TestUpdateRefusesANewerReleaseLine(t *testing.T) {
	newRelease := "v" + newerLine(t)
	tests := []struct {
		name       string
		cfg        config.Config
		asksGitHub bool
	}{
		{"the newest release", config.Config{ShowUpdate: true}, true},
		{"an explicit tag", config.Config{ShowUpdate: true, ReleaseTag: newRelease}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness()
			h.src.latest = newRelease

			code := h.upgrade(test.cfg)

			if code == 0 {
				t.Fatalf("exit code = 0 across release lines:\n%s", h.out.String())
			}
			if h.run.count() != 0 {
				t.Fatalf("commands = %v, want none", h.run.commands())
			}
			for _, question := range h.src.asked {
				if strings.HasPrefix(question, "Script") {
					t.Fatalf("a cross-line plugin target fetched %q", question)
				}
			}
			if !test.asksGitHub && len(h.src.asked) != 0 {
				t.Fatalf("a named tag asked GitHub %v, want no request", h.src.asked)
			}
			if !strings.Contains(h.out.String(), newRelease) {
				t.Fatalf("output does not name the target:\n%s", h.out.String())
			}
			if !strings.Contains(h.out.String(), "cliamp-rpcd --upgrade --update") {
				t.Fatalf("output does not name the combined command:\n%s", h.out.String())
			}
		})
	}
}

// --upgrade does the daemon half, and a plugin left behind is named rather than
// treated as a failure: the daemon install did what it was asked, and the plugin
// is a separate command by design.
func TestUpgradeNotesAnOlderPlugin(t *testing.T) {
	newRelease := "v" + newerLine(t)
	installed := olderLine(t)
	h := newHarness()
	h.src.latest = newRelease
	h.deps.pluginVersion = func(ctx context.Context, socket string) string {
		if socket != "/home/user/.config/cliamp/cliamp.sock" {
			t.Errorf("plugin version was read from %q, want the configured socket", socket)
		}
		return installed
	}

	if code := h.upgrade(config.Config{ShowUpgrade: true, CliampSocket: "/home/user/.config/cliamp/cliamp.sock"}); code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	if !strings.Contains(h.out.String(), "plugin v"+installed+" is installed, "+newRelease+" is available") {
		t.Fatalf("output does not name the plugin it left behind:\n%s", h.out.String())
	}
	if !strings.Contains(h.out.String(), "cliamp-rpcd --update") {
		t.Fatalf("output does not name the plugin command:\n%s", h.out.String())
	}
}

// A plugin already at the release just installed is not behind, so --upgrade
// says nothing about it. Without this, the note would appear on every run and be
// read as a failure.
func TestUpgradeIsQuietWhenThePluginIsCurrent(t *testing.T) {
	newRelease := "v" + newerLine(t)
	h := newHarness()
	h.src.latest = newRelease
	h.deps.pluginVersion = func(context.Context, string) string { return newRelease }

	if code := h.upgrade(config.Config{ShowUpgrade: true, CliampSocket: "/home/user/.config/cliamp/cliamp.sock"}); code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	if strings.Contains(h.out.String(), "is available") {
		t.Fatalf("--upgrade noted a plugin that is current:\n%s", h.out.String())
	}
}

// --preflight is the installer's gate: a Cliamp 3 player passes, a found older
// player fails, and a missing player passes because the daemon may be installed
// before Cliamp is.
func TestPreflightAllowsACliamp3Player(t *testing.T) {
	player := "/home/user/src/cliamp/cliamp"
	h := newHarness()
	h.deps.player = func(string) string { return player }
	h.run.byCommand = map[string][]byte{
		player + " plugins --help": []byte("COMMANDS:\n   reload       reload approved code for active plugins\n"),
	}

	code := preflight(context.Background(), config.Config{CliampSocket: "/home/user/.config/cliamp/cliamp.sock"}, h.deps, &h.out)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	if !strings.Contains(h.out.String(), "ok:") || !strings.Contains(h.out.String(), player) {
		t.Fatalf("preflight did not report the player it accepted:\n%s", h.out.String())
	}
}

func TestPreflightRefusesACliamp2Player(t *testing.T) {
	player := "/home/user/.local/bin/cliamp"
	h := newHarness()
	h.deps.player = func(string) string { return player }
	h.run.byCommand = map[string][]byte{
		player + " plugins --help": []byte("NAME:\n   cliamp plugins - manage plugins\n\nCOMMANDS:\n   install      install a plugin\n"),
	}

	code := preflight(context.Background(), config.Config{CliampSocket: "/home/user/.config/cliamp/cliamp.sock"}, h.deps, &h.out)

	if code == 0 {
		t.Fatalf("exit code = 0 for a Cliamp 2 player:\n%s", h.out.String())
	}
	if !strings.Contains(h.out.String(), player) || !strings.Contains(h.out.String(), "not Cliamp 3") {
		t.Fatalf("preflight does not explain the refusal:\n%s", h.out.String())
	}
}

func TestPreflightAllowsAMissingPlayer(t *testing.T) {
	h := newHarness()
	h.deps.player = func(string) string { return "" }
	h.deps.lookPath = lookPathWithout("cliamp")

	code := preflight(context.Background(), config.Config{CliampSocket: "/home/user/.config/cliamp/cliamp.sock"}, h.deps, &h.out)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	if h.run.count() != 0 {
		t.Fatalf("commands = %v, want none", h.run.commands())
	}
	if !strings.Contains(h.out.String(), "no Cliamp is running") {
		t.Fatalf("preflight does not explain the pass:\n%s", h.out.String())
	}
}

// The combined spelling means both halves before and after 2.0, so it carries
// no warning and is what a user can keep typing across the major.
func TestUpgradeAndUpdateTogetherInstallBoth(t *testing.T) {
	newRelease := "v" + newerLine(t)
	h := newHarness()
	h.src.latest = newRelease

	if code := h.upgrade(config.Config{ShowUpgrade: true, ShowUpdate: true}); code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, h.out.String())
	}
	if strings.Contains(h.out.String(), "in 2.0 --update") {
		t.Fatalf("the combined command printed the transitional note:\n%s", h.out.String())
	}
	if _, ok := lineFor(h.out.String(), "daemon"); !ok {
		t.Fatalf("the combined command did not update the daemon:\n%s", h.out.String())
	}
	if _, ok := lineFor(h.out.String(), "plugin"); !ok {
		t.Fatalf("the combined command did not update the plugin:\n%s", h.out.String())
	}
}
