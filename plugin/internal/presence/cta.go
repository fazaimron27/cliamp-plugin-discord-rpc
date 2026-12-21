package presence

// This file validates the optional user-configured CTA before it reaches the
// card: Discord rejects the whole activity when a button label or URL breaks
// its limits, so an invalid configuration must drop the button rather than the
// activity.

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/tracklink"
)

const (
	maxButtonLabelRunes = 32
	maxButtonURLRunes   = 512
)

// NewCTA validates a configured card button and returns its trimmed form. Both
// fields empty means no configured button and no error. A half-configured or
// invalid pair returns an error so the caller can omit the button and log the
// reason without risking Discord refusing the activity. Discord allows a 1-32
// character label and a 1-512 character URL; the URL must also be clean HTTPS
// with a non-empty host and no embedded credentials.
func NewCTA(label, target string) (Button, error) {
	label = strings.TrimSpace(label)
	target = strings.TrimSpace(target)
	if label == "" && target == "" {
		return Button{}, nil
	}
	if label == "" {
		return Button{}, fmt.Errorf("cta_label is required when cta_url is set")
	}
	if target == "" {
		return Button{}, fmt.Errorf("cta_url is required when cta_label is set")
	}
	if utf8.RuneCountInString(label) > maxButtonLabelRunes {
		return Button{}, fmt.Errorf("cta_label must be 1-%d characters", maxButtonLabelRunes)
	}
	if strings.IndexFunc(label, unicode.IsControl) >= 0 {
		return Button{}, fmt.Errorf("cta_label must not contain control characters")
	}
	if utf8.RuneCountInString(target) > maxButtonURLRunes {
		return Button{}, fmt.Errorf("cta_url must be 1-%d characters", maxButtonURLRunes)
	}
	if strings.IndexFunc(target, unicode.IsSpace) >= 0 {
		return Button{}, fmt.Errorf("cta_url must not contain whitespace")
	}
	parsed, ok := tracklink.PublishableHTTPS(target)
	if !ok || parsed.Hostname() == "" {
		return Button{}, fmt.Errorf("cta_url must be an HTTPS URL with a host and no embedded credentials")
	}
	return Button{Label: label, URL: target}, nil
}
