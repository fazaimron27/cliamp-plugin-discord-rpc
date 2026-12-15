// Package platform resolves the per-user locations the daemon shares with
// Cliamp: the configuration directory and the two files inside it the daemon
// reads.
package platform

// This file mirrors Cliamp's appdir resolution, because the daemon and the
// player have to agree on which tree they are reading. It is a copy rather than
// an import: the upstream package is internal to the Cliamp module and cannot be
// reached from here. Any change to the order below is a compatibility change,
// not a refactor, so it belongs with a test that says why.
//
// The order is CLIAMP_CONFIG_DIR, XDG_CONFIG_HOME, on Windows APPDATA with the
// legacy HOME fallback, HOME, and finally the platform's own idea of the home
// directory.

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// envLookup reads one environment variable and reports whether it was set, so a
// variable set to the empty string can be told from one that is absent.
type envLookup func(string) (string, bool)

// persistedConfigFiles lists files whose presence marks a configuration
// directory as holding user state rather than only ephemeral logs or sockets.
// The list is Cliamp's, so both processes classify a directory the same way.
var persistedConfigFiles = []string{
	"config.toml",
	"radios.toml",
	"radio_favorites.toml",
	"radio_countries.toml",
	"favorites.toml",
	"history.toml",
	"podcast_subscriptions.json",
	"podcast_progress.json",
	"ytmusic_cache.json",
	"ytmusic_classification.json",
	"qobuz_credentials.json",
	"spotify_credentials.json",
	"tidal_credentials.json",
	"ytmusic_credentials.json",
	"resume.json",
}

// persistedConfigDirs lists resource directories whose non-empty presence marks
// a configuration directory as holding user state. An empty directory does not:
// the daemon creates the tree before the player ever writes into it.
var persistedConfigDirs = []string{
	"playlists",
	"plugins",
	"themes",
}

// ConfigDir returns the Cliamp configuration directory.
//
// On Windows this is normally %APPDATA%\cliamp, but a HOME naming a different
// directory is an explicit customization and keeps the older HOME/.config
// behavior. A configuration directory still holding state from before the move
// is preferred until the APPDATA location has state of its own, so an upgrade
// does not strand a user's plugins or settings.
func ConfigDir() (string, error) {
	return configDir(runtime.GOOS, os.LookupEnv, os.UserHomeDir)
}

// DefaultSocketPath returns the Cliamp IPC socket path the daemon dials when no
// --socket flag was given.
func DefaultSocketPath() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "cliamp.sock"), nil
}

// DefaultConfigPath returns the Cliamp config.toml path the daemon reads
// credentials and artwork settings from when no --config flag was given.
func DefaultConfigPath() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.toml"), nil
}

// configDir is the testable form of ConfigDir: the operating system decides
// which Windows rule applies, and the two probes supply the environment and the
// home directory.
func configDir(goos string, lookup envLookup, userHome func() (string, error)) (string, error) {
	if dir, ok := lookup("CLIAMP_CONFIG_DIR"); ok && dir != "" {
		return dir, nil
	}
	if xdg, ok := lookup("XDG_CONFIG_HOME"); ok && xdg != "" {
		return filepath.Join(xdg, "cliamp"), nil
	}
	if goos == "windows" {
		if appData, ok := lookup("APPDATA"); ok && appData != "" {
			home, homeSet := lookup("HOME")
			profile, _ := userHome()
			if dir, ok := windowsDir(goos, appData, home, homeSet, profile); ok {
				return dir, nil
			}
		}
	}
	if home, ok := lookup("HOME"); ok && home != "" {
		return filepath.Join(home, ".config", "cliamp"), nil
	}
	home, err := userHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "cliamp"), nil
}

// windowsDir picks the Windows directory, and reports whether it found one. A
// customized HOME declines, which lets configDir continue to the shared HOME
// rule; anything else resolves to APPDATA unless the legacy tree still holds
// state and APPDATA does not.
func windowsDir(goos, appData, home string, homeSet bool, profile string) (string, bool) {
	if homeSet && home != "" && !sameHomeDir(goos, home, profile) {
		return "", false
	}
	legacy := ""
	if homeSet && home != "" {
		legacy = filepath.Join(home, ".config", "cliamp")
	} else if profile != "" {
		legacy = filepath.Join(profile, ".config", "cliamp")
	}
	appDir := filepath.Join(appData, "cliamp")
	if !hasPersistedConfig(appDir) && legacy != "" && legacy != appDir && hasPersistedConfig(legacy) {
		return legacy, true
	}
	return appDir, true
}

// hasPersistedConfig reports whether dir holds any file or resource directory
// that counts as user configuration.
func hasPersistedConfig(dir string) bool {
	if dir == "" {
		return false
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	for _, name := range persistedConfigFiles {
		info, err := os.Stat(filepath.Join(dir, name))
		if err == nil && !info.IsDir() {
			return true
		}
	}
	for _, name := range persistedConfigDirs {
		entries, err := os.ReadDir(filepath.Join(dir, name))
		if err == nil && len(entries) > 0 {
			return true
		}
	}
	return false
}

// sameHomeDir reports whether home names the same directory as the profile home.
// On Windows the comparison is by filesystem identity first, then by a spelling
// that ignores case, slash direction, and trailing separators, so Git Bash's
// C:\Users\Ann and C:/Users/Ann/ are one directory rather than two.
func sameHomeDir(goos, home, profile string) bool {
	if home == "" || profile == "" {
		return false
	}
	if goos != "windows" {
		return home == profile
	}
	homeInfo, homeErr := os.Stat(home)
	profileInfo, profileErr := os.Stat(profile)
	if homeErr == nil && profileErr == nil {
		return os.SameFile(homeInfo, profileInfo)
	}
	return normalizeHome(home) == normalizeHome(profile)
}

// normalizeHome reduces a Windows path spelling to a form two equal directories
// share.
func normalizeHome(path string) string {
	return strings.TrimSuffix(strings.ToUpper(filepath.ToSlash(filepath.Clean(path))), "/")
}
