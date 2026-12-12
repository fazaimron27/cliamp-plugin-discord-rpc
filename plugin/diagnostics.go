package main

// This file is the durable half of the plugin's diagnostics: it folds each
// publish attempt into one small record, throttles the write so a heartbeat
// does not rewrite the store every second, and renders the status and check
// commands from the record plus one live host reading. The record holds no
// track title, no path, and no credential, because it survives on disk and is
// printed on request.

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	diagnosticsKey        = "diagnostics"
	diagnosticsIntervalMS = 60_000
	diagnosticsLabelWidth = 12
)

// errNoPlayerState explains a withheld snapshot, where the player answered but
// had no status to publish.
var errNoPlayerState = errors.New("no player state available")

// lastDiagnosticsWriteMS is the host clock at the last store write. Cliamp
// serializes callbacks, so one instance reads and writes it alone.
var lastDiagnosticsWriteMS int64

// diagnosticRecord is the durable summary status and check report. It is
// deliberately identity-free: a track title, artist, album, and path are all
// absent, so the file cannot leak what was playing.
type diagnosticRecord struct {
	PluginVersion string `json:"plugin_version"`
	Transport     string `json:"transport"`
	Status        string `json:"status"`
	Publishable   bool   `json:"publishable"`
	LastPublishMS int64  `json:"last_publish_ms"`
	LastError     string `json:"last_error"`
	UpdatedMS     int64  `json:"updated_ms"`
}

// diagnosticsHost is the Cliamp surface these commands and the writer read.
// The Wasm entry point implements it against the live host; a native test
// implements it in memory, which is how the rendering and the persistence rule
// are tested without a Wasm runtime.
type diagnosticsHost interface {
	Now() (int64, error)
	Status() (string, error)
	Transport() (string, error)
	Snapshot() (snapshot, bool, error)
	Load() (diagnosticRecord, error)
	Save(diagnosticRecord) error
}

// diagnosticsView is one reading of the host, shared by both commands so each
// host call happens once. A load, transport, or snapshot failure is carried
// beside the value rather than aborting the report, because the report is what
// names the failure.
type diagnosticsView struct {
	record       diagnosticRecord
	recordErr    error
	transport    string
	transportErr error
	snap         snapshot
	haveSnap     bool
	snapErr      error
}

// command reports whether method is one of this plugin's commands and, when it
// is, runs it. The Wasm entry point calls this before the transport gate so a
// misconfigured transport can still be inspected from the status command.
func command(method string, host diagnosticsHost) (string, bool, error) {
	switch method {
	case "command.status":
		report, err := runStatus(host)
		return report, true, err
	case "command.check":
		report, err := runCheck(host)
		return report, true, err
	}
	return "", false, nil
}

// readDiagnostics takes the one host reading both commands share.
func readDiagnostics(host diagnosticsHost) diagnosticsView {
	view := diagnosticsView{}
	view.record, view.recordErr = host.Load()
	view.transport, view.transportErr = host.Transport()
	view.snap, view.haveSnap, view.snapErr = host.Snapshot()
	return view
}

// publishable reports whether the plugin would publish a snapshot right now,
// and why not when it would not. The transport check comes first because the
// WebAssembly plugin refuses to publish on any other transport.
func (v diagnosticsView) publishable() (bool, string) {
	if v.transportErr != nil {
		return false, "read transport: " + v.transportErr.Error()
	}
	if v.transport != defaultTransport {
		return false, fmt.Sprintf("transport %q is not supported", v.transport)
	}
	if v.snapErr != nil {
		return false, "read player state: " + v.snapErr.Error()
	}
	if !v.haveSnap {
		return false, errNoPlayerState.Error()
	}
	return true, ""
}

// runStatus renders the status command's short table: the release, the
// transport in use, the current status, whether a snapshot is publishable, and
// the last publish outcome. The live reading wins over the stored one, which
// stands in only when the live reading has nothing to say.
func runStatus(host diagnosticsHost) (string, error) {
	view := readDiagnostics(host)
	ok, reason := view.publishable()
	rows := [][2]string{
		{"plugin", pluginVersion},
		{"transport", view.transportValue()},
		{"status", view.statusValue()},
		{"publishable", yesNo(ok, reason)},
		{"last publish", timeValue(view.record.LastPublishMS)},
		{"last error", view.errorValue()},
	}
	return renderDiagnostics(rows), nil
}

// runCheck renders the check command: the same facts as status, each marked ok
// or failed, plus a final verdict. A check that finds a problem still returns
// the report rather than an error, because the report is the useful output and
// an error would replace it with one line.
func runCheck(host diagnosticsHost) (string, error) {
	view := readDiagnostics(host)
	ok, reason := view.publishable()
	transportOK := view.transportErr == nil && view.transport == defaultTransport
	statusOK := view.snapErr == nil && view.haveSnap && view.snap.Status != ""
	errorOK := view.recordErr == nil && view.record.LastError == ""
	allOK := transportOK && statusOK && ok && errorOK
	result := "attention"
	if allOK {
		result = "ok"
	}

	rows := [][2]string{
		{"transport", verdict(transportOK, view.transportValue())},
		{"status", verdict(statusOK, view.statusValue())},
		{"snapshot", verdict(ok, verdictReason(ok, reason, "publishable"))},
		{"last publish", timeValue(view.record.LastPublishMS)},
		{"last error", verdict(errorOK, view.errorValue())},
		{"result", verdict(allOK, result)},
	}
	return renderDiagnostics(rows), nil
}

// recordPublishAttempt folds one publish attempt into the durable record. It
// saves when the verdict changed, and otherwise at most once per interval,
// because playback.state arrives every second and the host replaces the store
// file atomically on every write. A missing or broken store is returned to the
// caller, which logs it without replacing the publish result that caused the
// attempt.
func recordPublishAttempt(host diagnosticsHost, snap snapshot, haveSnap bool, publishErr error) error {
	now, err := host.Now()
	if err != nil {
		return err
	}
	previous, err := host.Load()
	if err != nil {
		return err
	}
	next := previous
	next.PluginVersion = pluginVersion
	next.UpdatedMS = now
	next.Publishable = haveSnap
	if transport, transportErr := host.Transport(); transportErr == nil {
		next.Transport = transport
	}
	if haveSnap {
		next.Status = snap.Status
	} else if status, statusErr := host.Status(); statusErr == nil {
		next.Status = status
	}
	if publishErr != nil {
		next.LastError = publishErr.Error()
	} else if haveSnap {
		next.LastError = ""
		next.LastPublishMS = now
	}
	if !diagnosticsChanged(previous, next) && now-lastDiagnosticsWriteMS < diagnosticsIntervalMS {
		return nil
	}
	if err := host.Save(next); err != nil {
		return err
	}
	lastDiagnosticsWriteMS = now
	return nil
}

// diagnosticsChanged compares the durable meaning of two records, ignoring the
// two clocks so a heartbeat alone does not count as a change.
func diagnosticsChanged(a, b diagnosticRecord) bool {
	a.UpdatedMS, a.LastPublishMS = 0, 0
	b.UpdatedMS, b.LastPublishMS = 0, 0
	return a != b
}

// transportValue renders the configured transport, naming the one case the
// WebAssembly plugin cannot publish on.
func (v diagnosticsView) transportValue() string {
	if v.transportErr != nil {
		return "unavailable (" + v.transportErr.Error() + ")"
	}
	if v.transport == defaultTransport {
		return v.transport
	}
	return fmt.Sprintf("%s (not supported by this plugin)", v.transport)
}

// statusValue prefers the live status, falls back to the last one a publish
// recorded, and says so when neither exists.
func (v diagnosticsView) statusValue() string {
	if v.haveSnap && v.snap.Status != "" {
		return v.snap.Status
	}
	if v.record.Status != "" {
		return v.record.Status + " (last recorded)"
	}
	return "unknown"
}

// diagnosticsScreenRows builds the table the diagnostics screen shows: the
// current track's two visible lines, the presence state, and the same publish
// facts the status command prints. The screen is in memory, so the track can
// appear there even though the durable record never holds it.
func diagnosticsScreenRows(view diagnosticsView, hidden bool) [][]string {
	track := trackName(view.snap)
	if track == "" {
		track = "none"
	}
	presence := "visible"
	if hidden {
		presence = "hidden"
	}
	ok, reason := view.publishable()
	return [][]string{
		{"presence", presence},
		{"status", view.statusValue()},
		{"track", track},
		{"transport", view.transportValue()},
		{"publishable", yesNo(ok, reason)},
		{"last publish", timeValue(view.record.LastPublishMS)},
		{"last error", view.errorValue()},
	}
}

// errorValue renders the last publish error, or the store failure that hides
// it.
func (v diagnosticsView) errorValue() string {
	if v.recordErr != nil {
		return "unavailable (" + v.recordErr.Error() + ")"
	}
	if v.record.LastError == "" {
		return "none"
	}
	return v.record.LastError
}

// renderDiagnostics lays out the two-column table both commands print. The
// command budget is small, so this is the whole formatting layer.
func renderDiagnostics(rows [][2]string) string {
	var text strings.Builder
	for _, row := range rows {
		fmt.Fprintf(&text, "%-*s  %s\n", diagnosticsLabelWidth, row[0], row[1])
	}
	return strings.TrimSuffix(text.String(), "\n")
}

// yesNo renders a boolean with its reason when false, for the status row.
func yesNo(ok bool, reason string) string {
	if ok {
		return "yes"
	}
	if reason == "" {
		return "no"
	}
	return "no (" + reason + ")"
}

// verdict renders a check line: ok when the check passed, or fail followed by
// the value that explains it.
func verdict(ok bool, value string) string {
	if ok {
		return "ok (" + value + ")"
	}
	return "fail (" + value + ")"
}

// verdictReason chooses the text a passing verdict carries when the caller has
// no other value for it.
func verdictReason(ok bool, reason, fallback string) string {
	if !ok && reason != "" {
		return reason
	}
	return fallback
}

// timeValue renders a host millisecond clock as UTC RFC 3339, or never when no
// publish has succeeded.
func timeValue(ms int64) string {
	if ms <= 0 {
		return "never"
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}
