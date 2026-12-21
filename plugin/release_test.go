package main

// This file is the release-pin guard for the plugin module: it reads every
// file a release pin is written into and fails when one disagrees with
// pluginVersion. The plugin version constant is the sole release authority now
// that the daemon module has been retired.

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

// externalCliampVersion reports whether a version-shaped string on line names
// Cliamp rather than this project. The exemption is deliberately narrow: a line
// that also names this repository is still checked, so a stale install command
// cannot hide behind the word Cliamp.
func externalCliampVersion(line, found string) bool {
	if strings.Contains(line, "cliamp.git") {
		return true
	}
	return strings.Contains(line, "Cliamp") &&
		!strings.Contains(line, "cliamp-plugin-discord-rpc")
}

// TestReleasePinsAgreeWithPluginVersion guards against a missed version bump.
// plugin/snapshot.go is the source constant and plugin/plugin.json, the built
// artifact, the user agent, and the docs repeat it. The documentation pins are
// derived from the current release rather than hardcoded, so a pin left behind
// by a partial bump is rejected instead of tolerated.
//
// Those documents write the release both ways — v-prefixed in install commands
// and bare in sample output and prose — and scanning only the prefixed form
// leaves the bare ones to rot through a bump. Every version-shaped string is
// therefore scanned, with three narrow exemptions: a match inside a v-prefixed
// version, which the prefixed pass already covered; a Go version, which names
// the toolchain a contributor needs rather than this project's release; and a
// Cliamp release on a line that does not name this repository, such as the
// minimum Cliamp version.
//
// The release workflow is the last pin. Its tag check reads the version at run
// time rather than restating it, so any version written into a file is a pin
// nothing guards. Action pins are exempt — the v-prefixed string in
// `uses: actions/checkout@<sha> # v5.0.0` names another project's release, so
// bumping an action has nothing to do with pluginVersion — and no other
// version-shaped string belongs in the file.
func TestReleasePinsAgreeWithPluginVersion(t *testing.T) {
	number := pluginVersion
	major := strings.Split(number, ".")[0]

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

	t.Run("user agent", func(t *testing.T) {
		source := repoFile(t, filepath.Join("plugin", "internal", "artwork", "lastfm.go"))
		match := regexp.MustCompile(`(?m)^\s*userAgent = "cliamp-discord-rpc/([^"]+)"`).FindStringSubmatch(source)
		if match == nil {
			t.Fatal("plugin/internal/artwork/lastfm.go declares no userAgent")
		}
		if match[1] != number {
			t.Fatalf("plugin/internal/artwork/lastfm.go userAgent = %q, want %q", match[1], number)
		}
	})

	t.Run("documentation", func(t *testing.T) {
		allowed := map[string]bool{
			"v" + number: true,
		}
		for _, name := range []string{"README.md", "docs/building.md"} {
			source := repoFile(t, name)

			for _, loc := range regexp.MustCompile(`v[0-9]+\.[0-9]+\.[0-9]+`).FindAllStringIndex(source, -1) {
				found := source[loc[0]:loc[1]]
				line := lineAt(source, loc[0])
				if allowed[found] || externalCliampVersion(line, found) {
					continue
				}
				lineNumber := 1 + strings.Count(source[:loc[0]], "\n")
				t.Errorf("%s:%d pins %s, which is not the current release", name, lineNumber, found)
			}

			bare := regexp.MustCompile(`[0-9]+\.[0-9]+\.[0-9]+`)
			for _, loc := range bare.FindAllStringIndex(source, -1) {
				found := source[loc[0]:loc[1]]
				before := source[:loc[0]]
				line := lineAt(source, loc[0])
				if strings.HasSuffix(before, "v") || strings.HasSuffix(before, "Go ") || externalCliampVersion(line, found) {
					continue
				}
				if found != number {
					lineNumber := 1 + strings.Count(before, "\n")
					t.Errorf("%s:%d pins %s, want %s", name, lineNumber, found, number)
				}
			}
		}
	})

	t.Run("retired daemon surface", func(t *testing.T) {
		for _, name := range []string{
			"daemon",
			"test",
			"go.mod",
			"go.sum",
			"cliamp-rpcd.service",
			"install.sh",
			"install.ps1",
			"uninstall.sh",
			"uninstall.ps1",
			"docs/installing-macos.md",
			"docs/installing-windows.md",
			"docs/migrating-to-2.0.md",
		} {
			if _, err := os.Stat(filepath.Join("..", name)); err == nil {
				t.Errorf("%s still exists; the daemon path is retired", name)
			} else if !os.IsNotExist(err) {
				t.Errorf("stat %s: %v", name, err)
			}
		}
	})

	t.Run("migration guide", func(t *testing.T) {
		name := filepath.Join("docs", "migrating-to-"+major+".0.md")
		source := repoFile(t, name)
		for _, want := range []string{
			"Cliamp v3.1.0",
			"cliamp plugins install",
			"cliamp plugins call discord-rpc check",
			"allowed_ipc",
			"ipc allowlist required",
			"cliamp-rpcd",
		} {
			if !strings.Contains(source, want) {
				t.Errorf("%s does not mention %q", name, want)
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
		for _, want := range []string{
			"plugin/snapshot.go",
			`const pluginVersion = "`,
			`"v${declared}" != "${GITHUB_REF_NAME}"`,
			"docs/migrating-to-${major}.0.md",
		} {
			if !strings.Contains(source, want) {
				t.Errorf("release.yml does not contain the release guard %q", want)
			}
		}
	})
}
