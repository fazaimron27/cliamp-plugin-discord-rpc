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
func publishUnlessHidden(host interface{ Hidden() (bool, error) }, publish func() error) (bool, error) {
	hidden, err := host.Hidden()
	if err != nil {
		return false, err
	}
	if hidden {
		return true, nil
	}
	return false, publish()
}
