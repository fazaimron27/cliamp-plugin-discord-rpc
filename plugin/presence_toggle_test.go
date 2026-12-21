package main

// This file holds the presence toggle to its two effects: the stored flag
// flips with the key, and a hidden plugin clears the card until it is shown
// again.

import (
	"errors"
	"testing"
)

// fakePresenceHost is the toggle's host in memory: it records the publishes
// the key requests instead of reaching Cliamp.
type fakePresenceHost struct {
	hidden     bool
	setErr     error
	liveErr    error
	stoppedErr error
	live       int
	stopped    int
}

// Hidden returns the seeded flag.
func (h *fakePresenceHost) Hidden() (bool, error) {
	return h.hidden, nil
}

// SetHidden stores the flag.
func (h *fakePresenceHost) SetHidden(hidden bool) error {
	if h.setErr != nil {
		return h.setErr
	}
	h.hidden = hidden
	return nil
}

// PublishLive records a fresh-state publish.
func (h *fakePresenceHost) PublishLive() error {
	h.live++
	return h.liveErr
}

// PublishStopped records a clear-card publish.
func (h *fakePresenceHost) PublishStopped() error {
	h.stopped++
	return h.stoppedErr
}

// Hiding clears the card once, and showing publishes a fresh state once; the
// flag follows both.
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

// A per-second event stream must not repeat one store failure, but the same
// failure after a successful read is new again.
func TestPresenceWarnerLatchesDistinctFailures(t *testing.T) {
	var warner presenceWarner
	first := errors.New("store unavailable")

	if !warner.note(first) {
		t.Fatal("the first failure was suppressed")
	}
	if warner.note(first) {
		t.Fatal("the repeated failure was logged again")
	}
	if warner.note(nil) {
		t.Fatal("a successful read was reported as a warning")
	}
	if !warner.note(first) {
		t.Fatal("the failure was not logged again after a recovery")
	}
	if !warner.note(errors.New("store corrupt")) {
		t.Fatal("a different failure was suppressed")
	}
}
