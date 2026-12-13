package main

import "testing"

// The announcement is what Cliamp shows after a publish. The gate lives here
// rather than in the host handler, so a stopped or trackless snapshot can be
// held to saying nothing without a Cliamp host.
func TestAnnouncement(t *testing.T) {
	tests := []struct {
		name string
		snap snapshot
		want string
	}{
		{"playing", snapshot{Status: "playing", Artist: "Artist", Title: "Track"}, "Broadcasting to Discord: Artist - Track"},
		{"playing with album", snapshot{Status: "playing", Artist: "Artist", Title: "Track", Album: "Record"}, "Broadcasting to Discord: Artist - Track (Record)"},
		{"paused", snapshot{Status: "paused", Artist: "Artist", Title: "Track"}, "Broadcasting to Discord: Artist - Track"},
		{"stopped", snapshot{Status: "stopped", Artist: "Artist", Title: "Track"}, ""},
		{"no status", snapshot{Artist: "Artist", Title: "Track"}, ""},
		{"no track", snapshot{Status: "playing"}, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := announcement(test.snap); got != test.want {
				t.Fatalf("announcement(%+v) = %q, want %q", test.snap, got, test.want)
			}
		})
	}
}

// The duration is a product choice, not a host limit: 20 is what the README
// documents and what the Lua half sends, and it stays under Cliamp's 60-second
// clamp so the host does not shorten it.
func TestAnnouncementDuration(t *testing.T) {
	if announcementSecs != 20 {
		t.Fatalf("announcementSecs = %d, want 20", announcementSecs)
	}
}
