package artwork

// This file holds the artwork URL gate. Two rules decide whether a
// provider-supplied cover is published, and both are about not trusting it:
// the URL must be clean HTTPS with no credential, and its host must be on a
// provider's verified cover-host allowlist. The hosts themselves are owned by
// the provider definitions, so a source's path policy and its cover hosts stay
// in one place; this file is the single gate every candidate image passes.

import (
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/provider"
)

// artworkURL returns raw only when it is a URL the plugin may publish and it
// names a host on a provider's cover-host allowlist. Every candidate image
// goes through it, so the image is held to one rule.
//
// The host test is exact equality after folding case, with only whitespace
// trimming. A suffix test would accept i.scdn.co.evil.example, and dropping a
// leading www. or m. the way the provider path normalisation does — which is
// right for the hosts a person may spell by hand — would accept m.i.scdn.co as
// i.scdn.co.
func artworkURL(raw string) string {
	return provider.CoverURL(raw)
}

// Usable reports whether raw is an artwork URL the plugin may publish: HTTPS,
// carrying no credential, and naming a host on the allowlist. The resolver asks
// it of every candidate image, and the engine asks it of the state cover before
// deciding whether Last.fm could add anything. Both are the same question, so
// both go through the same rule.
func Usable(raw string) bool {
	return artworkURL(raw) != ""
}
