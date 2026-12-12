package main

// This file holds the presence toggle to its two effects: the stored flag
// flips with the key, and a hidden plugin publishes nothing until it is shown
// again.

import (
	"errors"
	"testing"
)

// fakePresenceHost is the toggle's host in memory: it records the publishes the
// key requests instead of reaching Cliamp.
type fakePresenceHost struct {
	hidden     bool
	hiddenErr  error
	setErr     error
	liveErr    error
	stoppedErr error
	live       int
	stopped    int
}

// Hidden returns the seeded flag.
func (h *fakePresenceHost) Hidden() (bool, error) {
	return h.hidden, h.hiddenErr
}

// SetHidden stores the flag.
func (h *fakePresenceHost) SetHidden(hidden bool) error {
	if h.setErr != nil {
		return h.setErr
	}
	h.hidden = hidden
	return nil
}

// PublishLive records a fresh-snapshot publish.
func (h *fakePresenceHost) PublishLive() error {
	h.live++
	return h.liveErr
}

// PublishStopped records a clear-card publish.
func (h *fakePresenceHost) PublishStopped() error {
	h.stopped++
	return h.stoppedErr
}

// Hiding clears the card once, and showing publishes a fresh snapshot once;
// the flag follows both.
func TestTogglePresenceHidesThenShows(t *testing.T) {
	host := &fakePresenceHost{}

	hidden, err := togglePresence(host)
	if err != nil {
		t.Fatal(err)
	}
	if !hidden || !host.hidden {
		t.Fatalf("hidden = %v, flag = %v; want both true", hidden, host.hidden)
	}
	if host.stopped != 1 || host.live != 0 {
		t.Fatalf("stopped = %d, live = %d; want one clear", host.stopped, host.live)
	}

	hidden, err = togglePresence(host)
	if err != nil {
		t.Fatal(err)
	}
	if hidden || host.hidden {
		t.Fatalf("hidden = %v, flag = %v; want both false", hidden, host.hidden)
	}
	if host.stopped != 1 || host.live != 1 {
		t.Fatalf("stopped = %d, live = %d; want one fresh publish", host.stopped, host.live)
	}
}

// A flag that cannot be stored leaves the card exactly as it was, so a failed
// toggle is not half-applied.
func TestTogglePresenceStopsWhenTheFlagCannotBeStored(t *testing.T) {
	host := &fakePresenceHost{setErr: errors.New("store unavailable")}

	if _, err := togglePresence(host); err == nil {
		t.Fatal("toggle succeeded with an unwritable flag")
	}
	if host.stopped != 0 || host.live != 0 {
		t.Fatalf("published stopped %d, live %d; want neither", host.stopped, host.live)
	}
	if host.hidden {
		t.Fatal("flag changed despite the failed write")
	}
}

// A hidden plugin drops every playback event, and a visible one publishes each
// event; a flag that cannot be read is an error rather than a guess.
func TestPublishUnlessHidden(t *testing.T) {
	publish := func(calls *int) func() error {
		return func() error {
			*calls++
			return nil
		}
	}

	visible := &fakePresenceHost{}
	calls := 0
	suppressed, err := publishUnlessHidden(visible, publish(&calls))
	if err != nil || suppressed || calls != 1 {
		t.Fatalf("visible: suppressed = %v, err = %v, calls = %d", suppressed, err, calls)
	}

	hidden := &fakePresenceHost{hidden: true}
	calls = 0
	suppressed, err = publishUnlessHidden(hidden, publish(&calls))
	if err != nil || !suppressed || calls != 0 {
		t.Fatalf("hidden: suppressed = %v, err = %v, calls = %d", suppressed, err, calls)
	}

	broken := &fakePresenceHost{hiddenErr: errors.New("store unavailable")}
	calls = 0
	if _, err := publishUnlessHidden(broken, publish(&calls)); err == nil {
		t.Fatal("a failed flag read published anyway")
	}
	if calls != 0 {
		t.Fatalf("published %d time(s) after a failed flag read", calls)
	}
}
