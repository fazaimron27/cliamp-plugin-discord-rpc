package main

import (
	"testing"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
)

// The announcement is what Cliamp shows after a publish. The gate lives here
// rather than in the host handler, so a stopped or trackless state can be
// held to saying nothing without a Cliamp host.
func TestAnnouncement(t *testing.T) {
	tests := []struct {
		name  string
		state playback.State
		want  string
	}{
		{"playing", playback.State{Status: "playing", Artist: "Artist", Title: "Track"}, "Broadcasting to Discord: Artist - Track"},
		{"playing with album", playback.State{Status: "playing", Artist: "Artist", Title: "Track", Album: "Record"}, "Broadcasting to Discord: Artist - Track (Record)"},
		{"paused", playback.State{Status: "paused", Artist: "Artist", Title: "Track"}, "Broadcasting to Discord: Artist - Track"},
		{"stopped", playback.State{Status: "stopped", Artist: "Artist", Title: "Track"}, ""},
		{"no status", playback.State{Artist: "Artist", Title: "Track"}, ""},
		{"no track", playback.State{Status: "playing"}, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := announcement(test.state); got != test.want {
				t.Fatalf("announcement(%+v) = %q, want %q", test.state, got, test.want)
			}
		})
	}
}

// The duration is a product choice, not a host limit: 20 is what the README
// documents, and it stays under Cliamp's 60-second clamp so the host does not
// shorten it.
func TestAnnouncementDuration(t *testing.T) {
	if announcementSecs != 20 {
		t.Fatalf("announcementSecs = %d, want 20", announcementSecs)
	}
}
