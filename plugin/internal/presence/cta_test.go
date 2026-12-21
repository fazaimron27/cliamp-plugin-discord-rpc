package presence_test

// This file tests validation of the optional custom CTA before it can reach a
// Discord activity: empty configuration, trimming, Discord's button limits, and
// the HTTPS URL rule.

import (
	"strings"
	"testing"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/presence"
)

// Setting neither field means no custom CTA and no error, so a default install
// keeps only the app button.
func TestNewCTAAllowsAnUnconfiguredButton(t *testing.T) {
	for _, values := range [][2]string{{"", ""}, {"   ", "\t"}} {
		button, err := presence.NewCTA(values[0], values[1])
		if err != nil {
			t.Fatalf("NewCTA(%q, %q) error = %v; want none", values[0], values[1], err)
		}
		if button != (presence.Button{}) {
			t.Fatalf("NewCTA(%q, %q) = %+v; want the zero button", values[0], values[1], button)
		}
	}
}

// Surrounding whitespace is trimmed from both fields before validation and
// publication.
func TestNewCTATrimsBothFields(t *testing.T) {
	button, err := presence.NewCTA("  Listen now  ", "  https://example.test/listen?from=discord  ")
	if err != nil {
		t.Fatal(err)
	}
	want := presence.Button{Label: "Listen now", URL: "https://example.test/listen?from=discord"}
	if button != want {
		t.Fatalf("NewCTA() = %+v; want %+v", button, want)
	}
}

// Discord's button limits are inclusive: a 32-character label and a 512-
// character URL both pass, and lengths below the minimum or above the maximum
// fail. The label is counted in characters rather than bytes, so a multi-byte
// label within the limit is accepted.
func TestNewCTAEnforcesDiscordButtonLimits(t *testing.T) {
	maxURL := "https://example.test/" + strings.Repeat("a", 512-len("https://example.test/"))
	cases := []struct {
		name    string
		label   string
		target  string
		wantErr bool
	}{
		{"shortest label", "A", "https://example.test", false},
		{"longest label", strings.Repeat("a", 32), "https://example.test", false},
		{"multi-byte label within cap", strings.Repeat("界", 32), "https://example.test", false},
		{"label over cap", strings.Repeat("a", 33), "https://example.test", true},
		{"longest URL", "Listen", maxURL, false},
		{"URL over cap", "Listen", maxURL + "a", true},
		{"blank label", "   ", "https://example.test", true},
		{"blank URL", "Listen", "   ", true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := presence.NewCTA(testCase.label, testCase.target)
			if (err != nil) != testCase.wantErr {
				t.Fatalf("NewCTA() error = %v, wantErr %v", err, testCase.wantErr)
			}
		})
	}
}

// A label with a line break or other control character is rejected because a
// button label is one line of text.
func TestNewCTARejectsControlCharactersInTheLabel(t *testing.T) {
	for _, label := range []string{"Listen\nnow", "Listen\tnow", "Listen\x00now"} {
		if _, err := presence.NewCTA(label, "https://example.test"); err == nil {
			t.Errorf("NewCTA(%q) succeeded; want a control-character error", label)
		}
	}
}

// The URL must be a clean HTTPS address with a host and no embedded
// credentials; malformed URLs and unsafe schemes fail before they can make
// Discord reject the activity.
func TestNewCTARequiresAPublishableHTTPSURL(t *testing.T) {
	bad := []string{
		"http://example.test/listen",
		"javascript:alert(1)",
		"ftp://example.test/listen",
		"https:///listen",
		"https://:443/listen",
		"https://user:secret@example.test/listen",
		"https://user@example.test/listen",
		"https://example.test/%zz",
		"https://example.test/listen with space",
		"not-a-url",
	}
	for _, target := range bad {
		t.Run(target, func(t *testing.T) {
			if _, err := presence.NewCTA("Listen", target); err == nil {
				t.Fatalf("NewCTA() accepted %q; want an error", target)
			}
		})
	}
	for _, target := range []string{
		"https://example.test/",
		"https://example.test/path?q=1#frag",
		"https://sub.example.test:8443/listen",
	} {
		t.Run(target, func(t *testing.T) {
			if _, err := presence.NewCTA("Listen", target); err != nil {
				t.Fatalf("NewCTA() rejected %q: %v", target, err)
			}
		})
	}
}
