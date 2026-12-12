package main

// This file is the user-facing presence toggle: one key flips a stored flag,
// hiding clears the card at once, and showing republishes a fresh snapshot. The
// event path asks the same flag before every publish, so a hidden plugin leaves
// the retained stopped document alone and a stream of playback events cannot
// bring the card back. The flag lives in the plugin store, which keeps the
// choice across a reload.

const (
	presenceKey = "presence_hidden"
	toggleKey   = "alt+d"
	screenKey   = "alt+s"
)

// presenceHost is the store and publish surface the toggle uses. The Wasm
// entry point implements it over the live host; a native test implements it in
// memory.
type presenceHost interface {
	Hidden() (bool, error)
	SetHidden(bool) error
	PublishLive() error
	PublishStopped() error
}

// togglePresence flips the stored flag and applies it. Hiding publishes a
// stopped snapshot so the card disappears at once; showing publishes a fresh
// snapshot so it returns without waiting for the next event. The new hidden
// state is returned for the caller's message.
func togglePresence(host presenceHost) (bool, error) {
	hidden, err := host.Hidden()
	if err != nil {
		return false, err
	}
	hidden = !hidden
	if err := host.SetHidden(hidden); err != nil {
		return false, err
	}
	if hidden {
		return true, host.PublishStopped()
	}
	return false, host.PublishLive()
}

// publishUnlessHidden is the event path. A hidden plugin does no work and
// leaves the retained stopped document in place, so playback events are
// silently dropped until the user shows the card again. The first return value
// reports whether the publish was suppressed.
//
// A flag read that fails publishes anyway and returns the read error as warning:
// the card is the plugin's primary job, so a broken store must not silence it.
// The caller logs warning at most once. err is the publish's own failure.
func publishUnlessHidden(host interface{ Hidden() (bool, error) }, publish func() error) (suppressed bool, warning, err error) {
	hidden, hiddenErr := host.Hidden()
	if hiddenErr != nil {
		return false, hiddenErr, publish()
	}
	if hidden {
		return true, nil, nil
	}
	return false, nil, publish()
}

// presenceWarner latches the last presence read warning, so a per-second event
// stream logs one line per distinct failure instead of one per beat. Cliamp
// serializes callbacks, so one instance updates it alone. A successful read
// clears the latch, which lets the same failure log again after a recovery.
type presenceWarner struct {
	last string
}

// note records a read error and reports whether it has not been logged yet. A
// nil error clears the latch.
func (w *presenceWarner) note(err error) bool {
	if err == nil {
		w.last = ""
		return false
	}
	if err.Error() == w.last {
		return false
	}
	w.last = err.Error()
	return true
}
