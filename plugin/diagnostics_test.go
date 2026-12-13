package main

// This file holds the diagnostics commands to their output and the durable
// record to its throttle rule. The record is what survives a restart, so the
// codec is tested with the same JSON the host store keeps.

import (
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

// fakeDiagnosticsHost is an in-memory host. Its Save keeps the record it is
// given, which is also the store round trip the real host performs.
type fakeDiagnosticsHost struct {
	nowMS        int64
	status       string
	transport    string
	transportErr error
	snap         snapshot
	haveSnap     bool
	snapErr      error
	record       diagnosticRecord
	loadErr      error
	saveErr      error
	saves        int
}

// Now returns the seeded clock.
func (h *fakeDiagnosticsHost) Now() (int64, error) {
	return h.nowMS, nil
}

// Status returns the seeded player status.
func (h *fakeDiagnosticsHost) Status() (string, error) {
	return h.status, nil
}

// Transport returns the seeded transport.
func (h *fakeDiagnosticsHost) Transport() (string, error) {
	return h.transport, h.transportErr
}

// Snapshot returns the seeded snapshot.
func (h *fakeDiagnosticsHost) Snapshot() (snapshot, bool, error) {
	return h.snap, h.haveSnap, h.snapErr
}

// Load returns the seeded record.
func (h *fakeDiagnosticsHost) Load() (diagnosticRecord, error) {
	return h.record, h.loadErr
}

// Save stores the record and counts the write.
func (h *fakeDiagnosticsHost) Save(record diagnosticRecord) error {
	if h.saveErr != nil {
		return h.saveErr
	}
	h.record = record
	h.saves++
	return nil
}

// The status table names all six facts the command promises: the release, the
// transport, the current status, whether a snapshot is publishable, the last
// successful publish, and the last error.
func TestStatusReportsEveryDiagnosticField(t *testing.T) {
	lastDiagnosticsWriteMS = 0
	publishMS := time.Date(2026, 12, 13, 5, 30, 0, 0, time.UTC).UnixMilli()
	host := &fakeDiagnosticsHost{
		transport: "ipc",
		snap:      snapshot{Status: "playing"},
		haveSnap:  true,
		record:    diagnosticRecord{LastPublishMS: publishMS},
	}

	out, err := runStatus(host)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"plugin        " + pluginVersion,
		"transport     ipc",
		"status        playing",
		"publishable   yes",
		"last publish  " + time.UnixMilli(publishMS).UTC().Format(time.RFC3339),
		"last error    none",
	}, "\n")
	if out != want {
		t.Fatalf("status =\n%s\nwant\n%s", out, want)
	}
}

// Without a live player the table says so and falls back to the status the
// last publish recorded, which is the whole reason the record is durable.
func TestStatusExplainsAWithheldSnapshot(t *testing.T) {
	lastDiagnosticsWriteMS = 0
	host := &fakeDiagnosticsHost{
		transport: "ipc",
		record:    diagnosticRecord{Status: "playing"},
	}

	out, err := runStatus(host)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "status        playing (last recorded)") {
		t.Errorf("status did not name the stored status:\n%s", out)
	}
	if !strings.Contains(out, "publishable   no (no player state available)") {
		t.Errorf("status did not explain the withheld snapshot:\n%s", out)
	}
}

// A transport the WebAssembly plugin cannot publish on is named twice: once as
// unsupported and once as the reason no snapshot is publishable.
func TestStatusNamesAnUnsupportedTransport(t *testing.T) {
	lastDiagnosticsWriteMS = 0
	host := &fakeDiagnosticsHost{
		transport: "file",
		snap:      snapshot{Status: "playing"},
		haveSnap:  true,
	}

	out, err := runStatus(host)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "transport     file (not supported by this plugin)") {
		t.Errorf("status did not name the transport:\n%s", out)
	}
	if !strings.Contains(out, `publishable   no (transport "file" is not supported)`) {
		t.Errorf("status did not explain the refused publish:\n%s", out)
	}
}

// A healthy plugin passes every check, and the verdict says so.
func TestCheckPassesOnAHealthyPlugin(t *testing.T) {
	lastDiagnosticsWriteMS = 0
	publishMS := time.Date(2026, 12, 13, 5, 30, 0, 0, time.UTC).UnixMilli()
	host := &fakeDiagnosticsHost{
		transport: "ipc",
		snap:      snapshot{Status: "playing"},
		haveSnap:  true,
		record:    diagnosticRecord{LastPublishMS: publishMS},
	}

	out, err := runCheck(host)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "last publish") {
			continue
		}
		if !strings.Contains(line, "ok (") {
			t.Errorf("check line %q is not passing:\n%s", line, out)
		}
	}
	if !strings.Contains(out, "result        ok (ok)") {
		t.Errorf("check verdict is not ok:\n%s", out)
	}
}

// Each failure has its own line and the verdict turns to attention, while the
// rest of the report still prints.
func TestCheckNamesEachFailure(t *testing.T) {
	lastDiagnosticsWriteMS = 0
	host := &fakeDiagnosticsHost{
		transport: "file",
		snap:      snapshot{Status: "playing"},
		haveSnap:  true,
		record:    diagnosticRecord{LastError: "publish failed"},
	}

	out, err := runCheck(host)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "transport     fail (file (not supported by this plugin))") {
		t.Errorf("check did not flag the transport:\n%s", out)
	}
	if !strings.Contains(out, "last error    fail (publish failed)") {
		t.Errorf("check did not flag the error:\n%s", out)
	}
	if !strings.Contains(out, "result        fail (attention)") {
		t.Errorf("check verdict is not attention:\n%s", out)
	}
}

// A success writes the record once, an unchanged heartbeat waits for the
// interval, and the interval passing writes the fresh time.
func TestRecordPublishThrottlesAnUnchangedHeartbeat(t *testing.T) {
	lastDiagnosticsWriteMS = 0
	t.Cleanup(func() { lastDiagnosticsWriteMS = 0 })
	host := &fakeDiagnosticsHost{nowMS: 1_000, transport: "ipc", status: "playing"}
	snap := snapshot{Status: "playing"}

	if err := recordPublishAttempt(host, snap, true, nil); err != nil {
		t.Fatal(err)
	}
	if host.saves != 1 {
		t.Fatalf("saves = %d, want 1 after the first attempt", host.saves)
	}
	if host.record.LastPublishMS != 1_000 || host.record.LastError != "" || !host.record.Publishable {
		t.Fatalf("record = %+v", host.record)
	}

	host.nowMS = 1_001
	if err := recordPublishAttempt(host, snap, true, nil); err != nil {
		t.Fatal(err)
	}
	if host.saves != 1 {
		t.Fatalf("saves = %d, want the heartbeat throttled", host.saves)
	}

	host.nowMS = 1_000 + diagnosticsIntervalMS
	if err := recordPublishAttempt(host, snap, true, nil); err != nil {
		t.Fatal(err)
	}
	if host.saves != 2 {
		t.Fatalf("saves = %d, want the interval to refresh the record", host.saves)
	}
	if host.record.LastPublishMS != host.nowMS {
		t.Fatalf("last publish = %d, want %d", host.record.LastPublishMS, host.nowMS)
	}
}

// An error is written at once even inside the interval, and a later success
// clears it while keeping the publish time it already had.
func TestRecordPublishClearsTheErrorAfterASuccess(t *testing.T) {
	lastDiagnosticsWriteMS = 0
	t.Cleanup(func() { lastDiagnosticsWriteMS = 0 })
	host := &fakeDiagnosticsHost{
		nowMS:     5_000,
		transport: "ipc",
		status:    "playing",
		record:    diagnosticRecord{LastPublishMS: 4_000},
	}
	snap := snapshot{Status: "playing"}

	if err := recordPublishAttempt(host, snap, true, errors.New("publish failed")); err != nil {
		t.Fatal(err)
	}
	if host.record.LastError != "publish failed" || host.record.LastPublishMS != 4_000 {
		t.Fatalf("failure record = %+v", host.record)
	}

	if err := recordPublishAttempt(host, snap, true, nil); err != nil {
		t.Fatal(err)
	}
	if host.record.LastError != "" {
		t.Fatalf("last error = %q, want it cleared", host.record.LastError)
	}
	if host.record.LastPublishMS != 5_000 {
		t.Fatalf("last publish = %d, want 5000", host.record.LastPublishMS)
	}
}

// A withheld snapshot records the player status but no publish time, so the
// status command can tell "nothing played" from "the last publish failed".
func TestRecordPublishNotesAWithheldSnapshot(t *testing.T) {
	lastDiagnosticsWriteMS = 0
	t.Cleanup(func() { lastDiagnosticsWriteMS = 0 })
	host := &fakeDiagnosticsHost{nowMS: 2_000, transport: "ipc", status: "playing"}

	if err := recordPublishAttempt(host, snapshot{}, false, errNoPlayerState); err != nil {
		t.Fatal(err)
	}
	if host.record.Publishable {
		t.Error("record marks an unavailable snapshot publishable")
	}
	if host.record.Status != "playing" {
		t.Errorf("status = %q, want the live player status", host.record.Status)
	}
	if host.record.LastError != errNoPlayerState.Error() {
		t.Errorf("last error = %q, want %q", host.record.LastError, errNoPlayerState)
	}
	if host.record.LastPublishMS != 0 {
		t.Errorf("last publish = %d, want it untouched", host.record.LastPublishMS)
	}
}

// The record may outlive the song, so its key set is fixed and deliberately
// identity-free: no title, artist, album, or path can appear on disk.
func TestDiagnosticRecordIsPathAndIdentityFree(t *testing.T) {
	data, err := json.Marshal(diagnosticRecord{})
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	want := []string{
		"last_error", "last_publish_ms", "plugin_version",
		"publishable", "status", "transport", "updated_ms",
	}
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("record keys = %v, want %v", keys, want)
	}
	for _, forbidden := range []string{"title", "artist", "album", "path"} {
		if strings.Contains(string(data), forbidden) {
			t.Errorf("record carries %q: %s", forbidden, data)
		}
	}
}

// The store keeps JSON, so a record written by one instance has to read back
// identical in the next.
func TestDiagnosticRecordRoundTripsThroughJSON(t *testing.T) {
	want := diagnosticRecord{
		PluginVersion: pluginVersion,
		Transport:     "ipc",
		Status:        "playing",
		Publishable:   true,
		LastPublishMS: 1_765_584_000_000,
		LastError:     "",
		UpdatedMS:     1_765_584_100_000,
	}
	data, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got diagnosticRecord
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("record = %+v, want %+v", got, want)
	}
}

// The diagnostics screen is the one place a track may be shown: it is in
// memory, unlike the durable record. It carries the live track, the presence
// state, and the same publish facts the status command prints.
func TestDiagnosticsScreenShowsTheLiveTrack(t *testing.T) {
	publishMS := time.Date(2026, 12, 13, 5, 30, 0, 0, time.UTC).UnixMilli()
	view := diagnosticsView{
		transport: "ipc",
		snap:      snapshot{Status: "playing", Artist: "Artist", Title: "Song", Album: "Record"},
		haveSnap:  true,
		record:    diagnosticRecord{LastPublishMS: publishMS},
	}

	got := make(map[string]string)
	for _, row := range diagnosticsScreenRows(view, true) {
		got[row[0]] = row[1]
	}
	want := map[string]string{
		"presence":     "hidden",
		"status":       "playing",
		"track":        "Artist - Song (Record)",
		"transport":    "ipc",
		"publishable":  "yes",
		"last publish": time.UnixMilli(publishMS).UTC().Format(time.RFC3339),
		"last error":   "none",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("screen rows = %v, want %v", got, want)
	}

	view.snap = snapshot{}
	view.haveSnap = false
	got = make(map[string]string)
	for _, row := range diagnosticsScreenRows(view, false) {
		got[row[0]] = row[1]
	}
	if got["track"] != "none" {
		t.Errorf("empty track row = %q, want none", got["track"])
	}
	if got["presence"] != "visible" {
		t.Errorf("presence row = %q, want visible", got["presence"])
	}
}

// Only the two declared commands are handled; an event method falls through to
// the publish path.
func TestCommandHandlesOnlyTheDeclaredMethods(t *testing.T) {
	host := &fakeDiagnosticsHost{transport: "ipc", snap: snapshot{Status: "playing"}, haveSnap: true}
	for _, method := range []string{"command.status", "command.check"} {
		out, handled, err := command(method, host)
		if !handled || err != nil {
			t.Errorf("command(%q) = handled %v, err %v", method, handled, err)
		}
		if strings.TrimSpace(out) == "" {
			t.Errorf("command(%q) returned no report", method)
		}
	}
	for _, method := range []string{"track.change", "command.unknown", ""} {
		if _, handled, _ := command(method, host); handled {
			t.Errorf("command(%q) was handled, want it to fall through", method)
		}
	}
}
