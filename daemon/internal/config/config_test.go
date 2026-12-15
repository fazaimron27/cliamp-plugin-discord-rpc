package config_test

// This file exercises the configuration surface from outside the package: the
// credentials Load resolves from the built-in default, the dedicated plugin
// section, the environment, and the command line; how a TOML value carrying an
// inline comment is read; and the version, check, and help flags. It is the
// external config_test package, so it sees a caller's view of the API.

import (
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/config"
)

// With no environment and no config file, Load falls back to the built-in
// application ID and leaves Last.fm scrobbling off.
func TestConfigUsesBuiltInApplicationID(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLIAMP_DISCORD_APP_ID", "")
	t.Setenv("CLIAMP_DISCORD_LASTFM_API_KEY", "")

	cfg, err := config.Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ApplicationID != config.DefaultApplicationID {
		t.Fatalf("application ID = %q, want built-in default", cfg.ApplicationID)
	}
	if cfg.LastFMAPIKey != "" {
		t.Fatalf("Last.fm API key = %q, want disabled by default", cfg.LastFMAPIKey)
	}
}

// Load's default socket and config paths come from the same resolution Cliamp
// uses, so an explicit config directory moves both halves together instead of
// leaving the daemon on the older HOME path.
func TestConfigDefaultsFollowCliampConfigDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)

	cfg, err := config.Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "cliamp.sock"); cfg.CliampSocket != want {
		t.Errorf("socket path = %q, want %q", cfg.CliampSocket, want)
	}
	if want := filepath.Join(dir, "config.toml"); cfg.CliampConfig != want {
		t.Errorf("config path = %q, want %q", cfg.CliampConfig, want)
	}
}

// Credentials come from the dedicated [plugins.discord-rpc] section, and an
// unrelated plugin's section holding a like-named key is not mistaken for it.
func TestConfigUsesDedicatedPluginSection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLIAMP_DISCORD_APP_ID", "")
	t.Setenv("CLIAMP_DISCORD_LASTFM_API_KEY", "")
	path := filepath.Join(home, "config.toml")
	data := "[plugins.cliamp-lastfm]\napi_key = \"scrobbling-key\"\n\n[plugins.discord-rpc]\napp_id = \"app-id\"\nlastfm_api_key = \"discord-key\"\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load([]string{"--config", path})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ApplicationID != "app-id" || cfg.LastFMAPIKey != "discord-key" {
		t.Fatalf("credentials = %q, %q", cfg.ApplicationID, cfg.LastFMAPIKey)
	}
}

// TOML allows a comment wherever whitespace is, a section header included, so
// the line is a header and everything after its closing bracket is a comment.
// Requiring the line to end in ] instead skipped the header, and the section
// stayed whatever it was before: the keys below it were attributed to the
// section above, and the header's own keys were never seen at all.
func TestConfigReadsSectionHeaderWithTrailingComment(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLIAMP_DISCORD_APP_ID", "")
	t.Setenv("CLIAMP_DISCORD_LASTFM_API_KEY", "")
	path := filepath.Join(home, "config.toml")
	data := "[plugins.discord-rpc] # the Discord bridge\napp_id = \"123\"\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load([]string{"--config", path})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ApplicationID != "123" {
		t.Errorf("application ID = %q, want %q", cfg.ApplicationID, "123")
	}
}

// A commented section header still closes the section above it, so a like-named
// key in the section below is not read as if it belonged to the wanted one.
// Without that, a [spotify] header carrying a comment left the Discord section
// in force over Spotify's keys, and Spotify's own application ID was handed to
// the Discord handshake in place of the built-in default.
func TestConfigSectionHeaderCommentEndsTheSectionAbove(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLIAMP_DISCORD_APP_ID", "")
	t.Setenv("CLIAMP_DISCORD_LASTFM_API_KEY", "")
	path := filepath.Join(home, "config.toml")
	data := "[plugins.discord-rpc]\nlastfm_api_key = \"discord-key\"\n\n[spotify] # my Spotify\napp_id = \"spotifys-own-id\"\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load([]string{"--config", path})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ApplicationID != config.DefaultApplicationID {
		t.Errorf("application ID = %q, want the built-in default", cfg.ApplicationID)
	}
}

// A quoted value followed by an inline comment used to keep its quote
// characters, because the quoted branch required a quote as the final character
// of the whole value and anything trailing it fell through to the unquoted path.
// An application ID carrying literal quotes reaches the Discord handshake and is
// rejected there, so the user sees a connection error rather than a
// configuration error; for the Last.fm key the same defect is silent, and
// artwork simply never appears.
func TestConfigParsesQuotedValueWithInlineComment(t *testing.T) {
	cases := []struct {
		name string
		line string
		want string
	}{
		{"bare quoted", `app_id = "123456789"`, "123456789"},
		{"quoted, spaced comment", `app_id = "123456789" # my app`, "123456789"},
		{"quoted, unspaced comment", `app_id = "123456789"# my app`, "123456789"},
		{"unquoted with comment", `app_id = 123456789 # my app`, "123456789"},
		{"single quoted", `app_id = '123456789'`, "123456789"},
		{"hash inside basic quotes", `app_id = "12#34"`, "12#34"},
		{"hash inside literal quotes", `app_id = '12#34'`, "12#34"},
		{"quoted, empty comment", `app_id = "123456789" #`, "123456789"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("CLIAMP_DISCORD_APP_ID", "")
			t.Setenv("CLIAMP_DISCORD_LASTFM_API_KEY", "")
			path := filepath.Join(home, "config.toml")
			data := "[plugins.discord-rpc]\n" + testCase.line + "\n"
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}

			cfg, err := config.Load([]string{"--config", path})
			if err != nil {
				t.Fatal(err)
			}
			if cfg.ApplicationID != testCase.want {
				t.Errorf("%s parsed as %q, want %q", testCase.line, cfg.ApplicationID, testCase.want)
			}
		})
	}
}

// With both credentials in the environment and no config file, Load uses the
// environment values rather than the built-in default.
func TestConfigEnvironmentOverridesFileAndBuiltInDefault(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLIAMP_DISCORD_APP_ID", "env-app")
	t.Setenv("CLIAMP_DISCORD_LASTFM_API_KEY", "env-key")
	cfg, err := config.Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ApplicationID != "env-app" || cfg.LastFMAPIKey != "env-key" {
		t.Fatalf("credentials = %q, %q", cfg.ApplicationID, cfg.LastFMAPIKey)
	}
}

// A log file can come from the flag or the environment, and the flag wins, the
// same order every other setting uses. It is empty when neither names one, which
// keeps stderr.
func TestConfigLogFilePrecedence(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLIAMP_RPC_LOG_FILE", "")

	cfg, err := config.Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LogFile != "" {
		t.Fatalf("LogFile = %q, want stderr by default", cfg.LogFile)
	}

	t.Setenv("CLIAMP_RPC_LOG_FILE", "/var/log/cliamp-rpcd.log")
	cfg, err = config.Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LogFile != "/var/log/cliamp-rpcd.log" {
		t.Fatalf("LogFile = %q, want the environment value", cfg.LogFile)
	}

	cfg, err = config.Load([]string{"--log-file", "/tmp/flag.log"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LogFile != "/tmp/flag.log" {
		t.Fatalf("LogFile = %q, want the flag value", cfg.LogFile)
	}
}

// A flag on the command line beats an environment variable set for the same
// setting.
func TestConfigCommandLineOverridesEnvironment(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLIAMP_DISCORD_APP_ID", "env-app")

	cfg, err := config.Load([]string{"--app-id", "flag-app"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ApplicationID != "flag-app" {
		t.Fatalf("application ID = %q, want command-line override", cfg.ApplicationID)
	}
}

// --version requests the version mode, and a load without the flag does not.
func TestConfigVersionFlag(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg, err := config.Load([]string{"--version"})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ShowVersion {
		t.Fatal("--version did not request the version")
	}
	off, err := config.Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if off.ShowVersion {
		t.Fatal("version requested without the flag")
	}
}

// --check requests the diagnostic mode, and a load without a flag requests
// neither mode.
//
// --check and --version are separate modes: asking for one must not trigger the
// other, or --version would start probing the environment.
func TestConfigCheckFlag(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg, err := config.Load([]string{"--check"})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ShowCheck {
		t.Fatal("--check did not request the diagnostic")
	}
	if cfg.ShowVersion {
		t.Fatal("--check also requested the version")
	}
	off, err := config.Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if off.ShowCheck || off.ShowVersion {
		t.Fatal("a mode was requested without its flag")
	}
}

// --help writes the option list to stderr, and that list names every option
// with two dashes, hides the application ID, and omits a boolean flag's zero
// value, which is not a useful default to print.
func TestConfigHelpUsesDoubleDashOptions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLIAMP_DISCORD_APP_ID", "secret-app-id")

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	originalStderr := os.Stderr
	os.Stderr = writer
	t.Cleanup(func() { os.Stderr = originalStderr })

	_, loadErr := config.Load([]string{"--help"})
	if closeErr := writer.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	output, readErr := io.ReadAll(reader)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !errors.Is(loadErr, flag.ErrHelp) {
		t.Fatalf("error = %v", loadErr)
	}

	help := string(output)
	for _, option := range []string{"--app-id", "--check", "--config", "--large-image", "--large-text", "--preflight", "--socket", "--update", "--upgrade", "--version"} {
		if !strings.Contains(help, option) {
			t.Errorf("help does not contain %q:\n%s", option, help)
		}
	}
	for _, removed := range []string{"--max-age", "--transport"} {
		if strings.Contains(help, removed) {
			t.Errorf("help still offers the removed option %q:\n%s", removed, help)
		}
	}
	if strings.Contains(help, "\n  -app-id") {
		t.Errorf("help contains single-dash option:\n%s", help)
	}
	if strings.Contains(help, "secret-app-id") {
		t.Errorf("help exposes application ID:\n%s", help)
	}
	if strings.Contains(help, `(default "false")`) || strings.Contains(help, `(default "true")`) {
		t.Errorf("help shows a boolean default:\n%s", help)
	}
}

// A tag is only meaningful with --upgrade or --update, so it is refused rather
// than ignored: a positional argument used to be discarded silently, and a user
// who typed a version would have had nothing installed and no complaint.
func TestLoadRejectsATagWithNoMode(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, args := range [][]string{
		{"v1.12.0"},
		{"--check", "v1.12.0"},
		{"--version", "v1.12.0"},
		{"--preflight", "v1.12.0"},
	} {
		if _, err := config.Load(args); err == nil {
			t.Fatalf("Load(%v) accepted a tag with no update mode", args)
		}
	}
}

// Installing and answering are different jobs for one process, so a command that
// asks for both is contradictory rather than a precedence question.
func TestLoadRejectsContradictoryModes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, args := range [][]string{
		{"--update", "--check"},
		{"--update", "--version"},
		{"--update", "--preflight"},
		{"--upgrade", "--check"},
		{"--upgrade", "--version"},
		{"--upgrade", "--preflight"},
		{"--preflight", "--check"},
		{"--preflight", "--version"},
	} {
		if _, err := config.Load(args); err == nil {
			t.Fatalf("Load(%v) accepted contradictory modes", args)
		}
	}
}

// The mode and its tag reach Config, and the tag keeps the spelling it was given:
// normalizing it, and refusing one this command cannot serve, are the update
// path's business rather than the parser's.
func TestLoadAcceptsTheUpdateMode(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLIAMP_DISCORD_APP_ID", "")
	t.Setenv("CLIAMP_DISCORD_LASTFM_API_KEY", "")
	tests := []struct {
		name string
		args []string
		tag  string
	}{
		{"update with no tag", []string{"--update"}, ""},
		{"update with a tag", []string{"--update", "v1.12.0"}, "v1.12.0"},
		{"update with a bare version", []string{"--update", "1.12.0"}, "1.12.0"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg, err := config.Load(test.args)
			if err != nil {
				t.Fatalf("Load(%v): %v", test.args, err)
			}
			if !cfg.ShowUpdate {
				t.Error("ShowUpdate = false, want true")
			}
			if cfg.ReleaseTag != test.tag {
				t.Errorf("ReleaseTag = %q, want %q", cfg.ReleaseTag, test.tag)
			}
		})
	}
}

// A second positional is a mistake rather than a list, and flag parsing stops at
// the first positional, so a flag after the tag is a second argument here. The
// usage text puts the tag last for that reason.
func TestLoadRejectsASecondPositional(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if _, err := config.Load([]string{"--update", "v1.12.0", "--check"}); err == nil {
		t.Fatal("Load accepted two positional arguments")
	}
}

// The usage line names the tag, because it is a positional and nothing else says
// the command takes one.
//
// This reads the line through --help rather than by calling the renderer, because
// this file is the external test package and the renderer is unexported: what a
// user sees on stderr is the assertion, and it is the stronger one anyway.
func TestUsageNamesTheTag(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	originalStderr := os.Stderr
	os.Stderr = writer
	t.Cleanup(func() { os.Stderr = originalStderr })

	_, loadErr := config.Load([]string{"--help"})
	if closeErr := writer.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	output, readErr := io.ReadAll(reader)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !errors.Is(loadErr, flag.ErrHelp) {
		t.Fatalf("error = %v", loadErr)
	}
	if !strings.Contains(string(output), "[options] [tag]") {
		t.Fatalf("usage = %q, want it to name the tag", output)
	}
}

// The artwork asset and its hover text are declared in the plugin's setup form,
// so the daemon has to read them from the same section the form writes.
// Otherwise the form would accept values that change nothing.
func TestConfigReadsArtworkSettingsFromThePluginSection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLIAMP_DISCORD_LARGE_IMAGE", "")
	t.Setenv("CLIAMP_DISCORD_LARGE_TEXT", "")
	path := filepath.Join(home, "config.toml")
	data := "[plugins.discord-rpc]\nlarge_image = \"custom-cover\"\nlarge_text = \"Listening in Cliamp\"\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load([]string{"--config", path})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LargeImage != "custom-cover" || cfg.LargeText != "Listening in Cliamp" {
		t.Fatalf("artwork settings = %q, %q", cfg.LargeImage, cfg.LargeText)
	}
}

// A flag and an environment variable outrank the file, as they do for the two
// credentials. The file is the shared half the plugin can also read, so an
// override from one side is a deliberate choice rather than a default.
func TestConfigArtworkSettingsPrecedence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, "config.toml")
	data := "[plugins.discord-rpc]\nlarge_image = \"from-file\"\nlarge_text = \"from-file-text\"\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("environment over the file", func(t *testing.T) {
		t.Setenv("CLIAMP_DISCORD_LARGE_IMAGE", "from-env")
		t.Setenv("CLIAMP_DISCORD_LARGE_TEXT", "from-env-text")
		cfg, err := config.Load([]string{"--config", path})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.LargeImage != "from-env" || cfg.LargeText != "from-env-text" {
			t.Fatalf("artwork settings = %q, %q; want the environment", cfg.LargeImage, cfg.LargeText)
		}
	})

	t.Run("flag over the environment", func(t *testing.T) {
		t.Setenv("CLIAMP_DISCORD_LARGE_IMAGE", "from-env")
		t.Setenv("CLIAMP_DISCORD_LARGE_TEXT", "from-env-text")
		cfg, err := config.Load([]string{
			"--config", path,
			"--large-image", "from-flag",
			"--large-text", "from-flag-text",
		})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.LargeImage != "from-flag" || cfg.LargeText != "from-flag-text" {
			t.Fatalf("artwork settings = %q, %q; want the flags", cfg.LargeImage, cfg.LargeText)
		}
	})

	t.Run("built-in defaults with no key", func(t *testing.T) {
		t.Setenv("CLIAMP_DISCORD_LARGE_IMAGE", "")
		t.Setenv("CLIAMP_DISCORD_LARGE_TEXT", "")
		empty := filepath.Join(home, "empty.toml")
		if err := os.WriteFile(empty, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.Load([]string{"--config", empty})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.LargeImage != "cliamp" || cfg.LargeText != "Cliamp" {
			t.Fatalf("artwork settings = %q, %q; want the built-in defaults", cfg.LargeImage, cfg.LargeText)
		}
	})
}

// 2.0 removed the file transport and the state document. The notes name the
// keys the user actually wrote and the release that stopped reading them, so an
// upgrade can clean up the file without guessing.
func TestDeprecationNotesNameLegacySettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLIAMP_DISCORD_APP_ID", "")
	t.Setenv("CLIAMP_DISCORD_LASTFM_API_KEY", "")
	path := filepath.Join(home, "config.toml")
	data := "[plugins.discord-rpc]\ntransport = \"file\"\nstate_path = \"/tmp/rpc-state.json\"\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load([]string{"--config", path})
	if err != nil {
		t.Fatal(err)
	}
	notes := cfg.DeprecationNotes()
	if len(notes) != 2 {
		t.Fatalf("DeprecationNotes() = %q, want two notes", notes)
	}
	joined := strings.Join(notes, "\n")
	for _, want := range []string{"transport", "state_path", "2.0"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the notes do not name %q:\n%s", want, joined)
		}
	}
	settings := cfg.DeprecatedSettings()
	if len(settings) != 2 || settings[0] != "transport" || settings[1] != "state_path" {
		t.Errorf("DeprecatedSettings() = %q, want transport and state_path", settings)
	}
}

// 2.0 removes the file transport, so the transport key is read only to report
// that it is ignored. A value 1.x would have rejected loads without error,
// because 2.0 has no transport to validate.
func TestLoadIgnoresLegacyTransportKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLIAMP_DISCORD_APP_ID", "")
	t.Setenv("CLIAMP_DISCORD_LASTFM_API_KEY", "")
	path := filepath.Join(home, "config.toml")
	data := "[plugins.discord-rpc]\ntransport = \"carrier-pigeon\"\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load([]string{"--config", path})
	if err != nil {
		t.Fatalf("Load() rejected a legacy key: %v", err)
	}
	if settings := cfg.DeprecatedSettings(); len(settings) != 1 || settings[0] != "transport" {
		t.Fatalf("DeprecatedSettings() = %q, want transport", settings)
	}
	for _, note := range cfg.DeprecationNotes() {
		if !strings.Contains(note, "ignored") {
			t.Errorf("note does not say the key is ignored: %q", note)
		}
	}
}

// The state path is the other key 2.0 removed. It is still read, because a
// leftover key the daemon silently drops is one the user cannot clean up.
func TestLoadIgnoresLegacyStatePath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLIAMP_DISCORD_APP_ID", "")
	t.Setenv("CLIAMP_DISCORD_LASTFM_API_KEY", "")
	path := filepath.Join(home, "config.toml")
	data := "[plugins.discord-rpc]\nstate_path = \"/tmp/rpc-state.json\"\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load([]string{"--config", path})
	if err != nil {
		t.Fatalf("Load() rejected a legacy key: %v", err)
	}
	if settings := cfg.DeprecatedSettings(); len(settings) != 1 || settings[0] != "state_path" {
		t.Fatalf("DeprecatedSettings() = %q, want state_path", settings)
	}
	for _, note := range cfg.DeprecationNotes() {
		if !strings.Contains(note, "ignored") {
			t.Errorf("note does not say the key is ignored: %q", note)
		}
	}
}

// A config that keeps the current transport is not deprecated, and neither is
// an absent file: the warning is about settings a user chose, not about the
// defaults 1.x would use anyway.
func TestDeprecationNotesIgnoreCurrentSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLIAMP_DISCORD_APP_ID", "")
	t.Setenv("CLIAMP_DISCORD_LASTFM_API_KEY", "")
	path := filepath.Join(home, "config.toml")
	if err := os.WriteFile(path, []byte("[plugins.discord-rpc]\ntransport = \"ipc\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load([]string{"--config", path})
	if err != nil {
		t.Fatal(err)
	}
	if notes := cfg.DeprecationNotes(); len(notes) != 0 {
		t.Errorf("DeprecationNotes() = %q, want none for the ipc transport", notes)
	}

	empty, err := config.Load([]string{"--config", filepath.Join(home, "absent.toml")})
	if err != nil {
		t.Fatal(err)
	}
	if notes := empty.DeprecationNotes(); len(notes) != 0 {
		t.Errorf("DeprecationNotes() = %q, want none without a config file", notes)
	}
}

// --preflight is the installer's gate: a mode of its own, answered and exited,
// with no tag and no combination with the other answer-only modes.
func TestLoadAcceptsThePreflightMode(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLIAMP_DISCORD_APP_ID", "")
	t.Setenv("CLIAMP_DISCORD_LASTFM_API_KEY", "")

	cfg, err := config.Load([]string{"--preflight"})
	if err != nil {
		t.Fatalf("Load(--preflight): %v", err)
	}
	if !cfg.ShowPreflight {
		t.Fatal("ShowPreflight = false, want true")
	}
	if cfg.ShowCheck || cfg.ShowVersion || cfg.ShowUpdate || cfg.ShowUpgrade {
		t.Fatalf("--preflight also requested another mode: %+v", cfg)
	}
}

// --upgrade is the daemon half on its own. It is a mode like --update, so it
// takes a tag and combines with --update but not with the answer-only modes.
func TestLoadAcceptsTheUpgradeMode(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLIAMP_DISCORD_APP_ID", "")
	t.Setenv("CLIAMP_DISCORD_LASTFM_API_KEY", "")
	tests := []struct {
		name   string
		args   []string
		tag    string
		update bool
	}{
		{"upgrade with no tag", []string{"--upgrade"}, "", false},
		{"upgrade with a tag", []string{"--upgrade", "v1.12.0"}, "v1.12.0", false},
		{"upgrade and update", []string{"--upgrade", "--update"}, "", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg, err := config.Load(test.args)
			if err != nil {
				t.Fatalf("Load(%v): %v", test.args, err)
			}
			if !cfg.ShowUpgrade {
				t.Error("ShowUpgrade = false, want true")
			}
			if cfg.ShowUpdate != test.update {
				t.Errorf("ShowUpdate = %v, want %v", cfg.ShowUpdate, test.update)
			}
			if cfg.ReleaseTag != test.tag {
				t.Errorf("ReleaseTag = %q, want %q", cfg.ReleaseTag, test.tag)
			}
		})
	}
}
