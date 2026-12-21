package diagnostics

// This file lays out the diagnostics screen rows and the two-column status and
// check tables, including their boolean, verdict, and time formatting.

import (
	"fmt"
	"strings"
	"time"
)

// ScreenRows builds the table the diagnostics screen shows: the current track's
// two visible lines, the presence state, and the same publish facts the status
// command prints. The screen is in memory, so the track can appear there even
// though the durable record never holds it.
func (s *Service) ScreenRows(hidden bool) [][]string {
	view := s.read()
	track := view.state.TrackName()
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
		{"publishable", yesNo(ok, reason)},
		{"last publish", timeValue(view.record.LastPublishMS)},
		{"last error", view.errorValue()},
	}
}

// renderDiagnostics lays out the two-column table both commands print. The
// command budget is small, so this is the whole formatting layer.
func renderDiagnostics(rows [][2]string) string {
	var text strings.Builder
	for _, row := range rows {
		fmt.Fprintf(&text, "%-*s  %s\n", 12, row[0], row[1])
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
