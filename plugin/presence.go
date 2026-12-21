package main

// This file is the user-facing presence toggle: one key flips a stored flag,
// hiding clears the card at once, and showing republishes a fresh state. The
// key lives in the plugin store, which keeps the choice across a reload.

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

// togglePresence flips the stored flag and applies it. Hiding clears the card
// at once; showing republishes a fresh state so it returns without waiting for
// the next event. The new hidden state is returned for the caller's message.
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
