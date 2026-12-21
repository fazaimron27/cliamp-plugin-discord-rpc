package main

// This file is the release-pin guard for the plugin module: it reads every
// remaining file a release pin is written into and fails when one disagrees
// with pluginVersion. The daemon module's guard also covers installer and
// archive pins while those files remain; this guard is the part that must
// survive their retirement.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// repoFile reads a file from the repository root. Go runs a test binary with
// its working directory set to the plugin directory, so the root is its
// parent.
func repoFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// lineAt returns the line containing offset without its newline. The
// documentation scan reads it to tell this project's pins from another
// project's: the version alone cannot say whose release it names, and the
// repository the line mentions can.
func lineAt(source string, offset int) string {
	start := strings.LastIndex(source[:offset], "\n") + 1
	end := strings.Index(source[offset:], "\n")
	if end < 0 {
		return source[start:]
	}
	return source[start : offset+end]
}

// TestReleasePinsAgreeWithPluginVersion guards against a missed version bump.
// plugin/snapshot.go is the source constant and plugin/plugin.json, the built
// artifact, and the docs repeat it. The documentation pins are derived from the
// current release rather than hardcoded, so a pin left behind by a partial
// bump is rejected instead of tolerated.
//
// Those documents write the release both ways — v-prefixed in install commands
// and bare in sample output and prose — and scanning only the prefixed form
// leaves the bare ones to rot through a bump. Every version-shaped string is
// therefore scanned, with two shapes exempted: a match inside a v-prefixed
// version, which the prefixed pass already covered, and a Go version, which
// names the toolchain a contributor needs rather than this project's release.
//
// A version on a line that names the upstream Cliamp repository is exempt for
// the same reason action pins are exempt in release.yml: it is another
// project's release, and the line carrying it can only be the clone pin in the
// build recipe. The exemption is that narrow on purpose. A line naming this
// repository still has its versions checked, so a stale install command cannot
// hide behind the word Cliamp.
//
// The release workflow is the last pin. Its tag check reads the version at run
// time rather than restating it, so any version written into a file is a pin
// nothing guards. Action pins are exempt — the v-prefixed string in
// `uses: actions/checkout@<sha> # v5.0.0` names another project's release, so
// bumping an action has nothing to do with pluginVersion — and no other
// version-shaped string belongs in the file.
func TestReleasePinsAgreeWithPluginVersion(t *testing.T) {
	number := pluginVersion

	t.Run("wasm plugin source", func(t *testing.T) {
		source := repoFile(t, filepath.Join("plugin", "snapshot.go"))
		match := regexp.MustCompile(`(?m)^const pluginVersion = "([^"]+)"`).FindStringSubmatch(source)
		if match == nil {
			t.Fatal("plugin/snapshot.go declares no pluginVersion")
		}
		if match[1] != number {
			t.Fatalf("plugin/snapshot.go pluginVersion = %q, want %q", match[1], number)
		}
	})

	t.Run("wasm plugin manifest", func(t *testing.T) {
		var manifest struct {
			Version string `json:"version"`
		}
		if err := json.Unmarshal([]byte(repoFile(t, filepath.Join("plugin", "plugin.json"))), &manifest); err != nil {
			t.Fatal(err)
		}
		if manifest.Version != number {
			t.Fatalf("plugin/plugin.json version = %q, want %q", manifest.Version, number)
		}
	})

	t.Run("documentation", func(t *testing.T) {
		allowed := map[string]bool{
			"v" + number: true,
		}
		for _, name := range []string{"README.md", "docs/building.md", "docs/installing-windows.md", "docs/installing-macos.md"} {
			source := repoFile(t, name)

			for _, loc := range regexp.MustCompile(`v[0-9]+\.[0-9]+\.[0-9]+`).FindAllStringIndex(source, -1) {
				found := source[loc[0]:loc[1]]
				if allowed[found] || strings.Contains(lineAt(source, loc[0]), "cliamp.git") {
					continue
				}
				line := 1 + strings.Count(source[:loc[0]], "\n")
				t.Errorf("%s:%d pins %s, which is not the current release", name, line, found)
			}

			bare := regexp.MustCompile(`[0-9]+\.[0-9]+\.[0-9]+`)
			for _, loc := range bare.FindAllStringIndex(source, -1) {
				found := source[loc[0]:loc[1]]
				before := source[:loc[0]]
				if strings.HasSuffix(before, "v") || strings.HasSuffix(before, "Go ") {
					continue
				}
				if found != number {
					line := 1 + strings.Count(before, "\n")
					t.Errorf("%s:%d pins %s, want %s", name, line, found, number)
				}
			}
		}
	})

	t.Run("release workflow", func(t *testing.T) {
		source := repoFile(t, ".github/workflows/release.yml")
		versioned := regexp.MustCompile(`v?[0-9]+\.[0-9]+\.[0-9]+`)
		for index, rawLine := range strings.Split(source, "\n") {
			if strings.Contains(rawLine, "uses:") {
				continue
			}
			for _, found := range versioned.FindAllString(rawLine, -1) {
				if found != number && found != "v"+number {
					t.Errorf("release.yml:%d names %s, which is neither the current release nor an action pin",
						index+1, found)
				}
			}
		}
	})
}
