package platform

// This file pins the configuration-directory order the daemon shares with
// Cliamp. The cases are the ones that decide whether the two processes look at
// the same tree: the Windows profile split, an explicitly customized HOME, and
// the legacy fallback for a config written before Cliamp moved to APPDATA.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// lookup turns a map into the environment probe configDir takes, so a case can
// distinguish an unset variable from one set to the empty string.
func lookup(env map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		value, ok := env[key]
		return value, ok
	}
}

// homeDir returns the user-home probe for a case.
func homeDir(home string, err error) func() (string, error) {
	return func() (string, error) { return home, err }
}

// windowsCase lays out the three directories a Windows resolution can choose
// between, each under its own temporary root so one subtest cannot seed the
// next.
func windowsCase(t *testing.T) (home, appData, legacy string) {
	t.Helper()
	root := t.TempDir()
	home = filepath.Join(root, "Users", "Ann")
	appData = filepath.Join(root, "AppData", "Roaming")
	legacy = filepath.Join(home, ".config", "cliamp")
	return home, appData, legacy
}

// writeConfig puts a config.toml in dir, which is what marks a directory as
// holding persisted configuration.
func writeConfig(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// The precedence cases are the ones that never touch the filesystem: an
// explicit override beats XDG, XDG beats HOME, and a Windows run without
// APPDATA falls through to the same HOME rule every other platform uses.
func TestConfigDirPrecedence(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	tests := []struct {
		name string
		goos string
		env  map[string]string
		want string
	}{
		{
			name: "explicit override",
			goos: "linux",
			env: map[string]string{
				"CLIAMP_CONFIG_DIR": filepath.Join(root, "explicit"),
				"XDG_CONFIG_HOME":   filepath.Join(root, "xdg"),
				"HOME":              home,
			},
			want: filepath.Join(root, "explicit"),
		},
		{
			name: "XDG_CONFIG_HOME",
			goos: "linux",
			env: map[string]string{
				"XDG_CONFIG_HOME": filepath.Join(root, "xdg"),
				"HOME":            home,
			},
			want: filepath.Join(root, "xdg", "cliamp"),
		},
		{
			name: "HOME",
			goos: "linux",
			env:  map[string]string{"HOME": home},
			want: filepath.Join(home, ".config", "cliamp"),
		},
		{
			name: "Windows without APPDATA",
			goos: "windows",
			env:  map[string]string{"HOME": home},
			want: filepath.Join(home, ".config", "cliamp"),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := configDir(test.goos, lookup(test.env), homeDir(home, nil))
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("configDir() = %q, want %q", got, test.want)
			}
		})
	}
}

// A Windows HOME that mirrors the profile is the ordinary case, not a
// customization: Git Bash and MSYS spell the same directory that way, and
// honoring it as custom would put the daemon under HOME/.config while the player
// reads APPDATA. Only a HOME naming a different directory falls through.
func TestConfigDirWindowsProfile(t *testing.T) {
	t.Run("profile HOME uses APPDATA", func(t *testing.T) {
		home, appData, _ := windowsCase(t)
		got, err := configDir("windows", lookup(map[string]string{"APPDATA": appData, "HOME": home}), homeDir(home, nil))
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(appData, "cliamp"); got != want {
			t.Fatalf("configDir() = %q, want %q", got, want)
		}
	})

	t.Run("customized HOME wins", func(t *testing.T) {
		home, appData, _ := windowsCase(t)
		custom := filepath.Join(filepath.Dir(home), "custom-home")
		got, err := configDir("windows", lookup(map[string]string{"APPDATA": appData, "HOME": custom}), homeDir(home, nil))
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(custom, ".config", "cliamp"); got != want {
			t.Fatalf("configDir() = %q, want %q", got, want)
		}
	})

	t.Run("legacy config.toml wins when APPDATA has none", func(t *testing.T) {
		home, appData, legacy := windowsCase(t)
		writeConfig(t, legacy)
		got, err := configDir("windows", lookup(map[string]string{"APPDATA": appData, "HOME": home}), homeDir(home, nil))
		if err != nil {
			t.Fatal(err)
		}
		if got != legacy {
			t.Fatalf("configDir() = %q, want legacy %q", got, legacy)
		}
	})

	t.Run("legacy plugins directory is persisted configuration", func(t *testing.T) {
		home, appData, legacy := windowsCase(t)
		if err := os.MkdirAll(filepath.Join(legacy, "plugins", "provider"), 0o700); err != nil {
			t.Fatal(err)
		}
		got, err := configDir("windows", lookup(map[string]string{"APPDATA": appData, "HOME": home}), homeDir(home, nil))
		if err != nil {
			t.Fatal(err)
		}
		if got != legacy {
			t.Fatalf("configDir() = %q, want legacy %q", got, legacy)
		}
	})

	t.Run("persisted APPDATA wins over legacy", func(t *testing.T) {
		home, appData, legacy := windowsCase(t)
		writeConfig(t, filepath.Join(appData, "cliamp"))
		writeConfig(t, legacy)
		got, err := configDir("windows", lookup(map[string]string{"APPDATA": appData, "HOME": home}), homeDir(home, nil))
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(appData, "cliamp"); got != want {
			t.Fatalf("configDir() = %q, want %q", got, want)
		}
	})

	t.Run("HOME unset uses the profile directory", func(t *testing.T) {
		home, appData, _ := windowsCase(t)
		got, err := configDir("windows", lookup(map[string]string{"APPDATA": appData}), homeDir(home, nil))
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(appData, "cliamp"); got != want {
			t.Fatalf("configDir() = %q, want %q", got, want)
		}
	})

	t.Run("empty APPDATA falls through to HOME", func(t *testing.T) {
		home, _, _ := windowsCase(t)
		got, err := configDir("windows", lookup(map[string]string{"APPDATA": "", "HOME": home}), homeDir(home, nil))
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(home, ".config", "cliamp"); got != want {
			t.Fatalf("configDir() = %q, want %q", got, want)
		}
	})
}

// With no environment at all, the last resort is the platform's own home
// directory, which is the only input left.
func TestConfigDirFallsBackToUserHomeDir(t *testing.T) {
	home := t.TempDir()
	got, err := configDir("linux", lookup(nil), homeDir(home, nil))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".config", "cliamp"); got != want {
		t.Fatalf("configDir() = %q, want %q", got, want)
	}
}

// A home directory that cannot be resolved is an error rather than a relative
// path, because a daemon with no idea where HOME is cannot read the config the
// player wrote.
func TestConfigDirReturnsUserHomeDirError(t *testing.T) {
	want := errors.New("no home")
	if _, err := configDir("linux", lookup(nil), homeDir("", want)); !errors.Is(err, want) {
		t.Fatalf("configDir() error = %v, want %v", err, want)
	}
}

// The two path helpers are the only callers the daemon needs, and both have to
// put their file in the resolved directory rather than beside it.
func TestDefaultPathsJoinConfigDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	socket, err := DefaultSocketPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "cliamp.sock"); socket != want {
		t.Fatalf("DefaultSocketPath() = %q, want %q", socket, want)
	}
	config, err := DefaultConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "config.toml"); config != want {
		t.Fatalf("DefaultConfigPath() = %q, want %q", config, want)
	}
}
