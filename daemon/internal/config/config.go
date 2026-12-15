// Package config loads and validates cliamp-rpcd configuration.
package config

// This file is the configuration surface: it names the settings the daemon runs
// on and reads them from flags, environment variables, and Cliamp's config.toml.
//
// Two keys in that file belonged to the Lua plugin 2.0 removed: `transport` and
// `state_path`. They are still read, but only so the daemon can say they are
// ignored and name them for removal. Reading them is not validation: a value
// 1.x would have rejected is ignored like any other, because there is no longer
// a transport to point anywhere.

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/platform"
)

// DefaultApplicationID is the community-maintained Cliamp Discord application,
// used for presence unless a custom ID is supplied through --app-id,
// CLIAMP_DISCORD_APP_ID, or the plugin section of Cliamp's config file.
const DefaultApplicationID = "1537329890829926400"

// transportIPC is the only value of the removed transport key that described
// this daemon's behavior. An explicit "ipc" is therefore not reported: it names
// nothing the user has to change, while every other value is a leftover from a
// player line 2.0 does not support.
const transportIPC = "ipc"

// Config contains all runtime settings needed by the daemon.
type Config struct {
	// ShowVersion asks the caller to print the version and exit instead of
	// running the daemon.
	ShowVersion bool
	// ShowCheck asks the caller to probe the runtime environment, report, and
	// exit instead of running the daemon.
	ShowCheck bool
	// ShowUpdate asks the caller to install the newest plugin release, or the
	// tag in ReleaseTag, and exit instead of running the daemon. It no longer
	// installs the daemon; --upgrade is the daemon half.
	ShowUpdate bool
	// ShowUpgrade asks the caller to install only the daemon half of the
	// newest release, or of the tag in ReleaseTag, and exit instead of
	// running the daemon. The plugin half needs a player and a trust
	// approval, so it is a separate switch.
	ShowUpgrade bool
	// ShowPreflight asks the caller to check whether the installed Cliamp can
	// run this release, then exit. It is the installer's gate, not a runtime
	// probe: a missing player passes, because the daemon may be installed
	// before Cliamp is.
	ShowPreflight bool
	// ReleaseTag is the release to install, named on the command line. It is
	// empty unless ShowUpdate or ShowUpgrade is set, and it is the tag as the
	// user typed it: normalizing it, refusing one older than the running
	// release, and refusing a cross-line plugin target all belong to whoever
	// installs it. With no tag, one is derived from GitHub instead.
	ReleaseTag string

	// LogFile is where the daemon appends its log lines. An empty value keeps
	// stderr, which is right for a terminal and for a service manager that
	// captures it.
	LogFile string

	ApplicationID string
	CliampSocket  string
	CliampConfig  string
	LargeImage    string
	LargeText     string
	LastFMAPIKey  string
	// TransportFromFile is the raw transport key config.toml carried, kept only
	// so the daemon can report that 2.0 ignores it.
	TransportFromFile string
	// StatePathFromFile is the raw state_path key config.toml carried, kept for
	// the same reason.
	StatePathFromFile string
}

// DeprecationNotes returns one line per setting 2.0 no longer reads. They are
// still parsed so the daemon can name what it ignored, rather than staying
// silent about a key that used to change the behavior of the half the user is
// missing.
func (c Config) DeprecationNotes() []string {
	var notes []string
	if c.ignoresFileTransport() {
		notes = append(notes, fmt.Sprintf(
			"plugins.discord-rpc.transport = %q is ignored since 2.0: the WebAssembly plugin always publishes over IPC, so the key can be removed",
			c.TransportFromFile,
		))
	}
	if c.StatePathFromFile != "" {
		notes = append(notes, "plugins.discord-rpc.state_path is ignored since 2.0: the state document belonged to Cliamp 1, so the key can be removed")
	}
	return notes
}

// DeprecatedSettings names the keys in DeprecationNotes, in the same order, for
// a report line that has room for the names but not the sentences.
func (c Config) DeprecatedSettings() []string {
	var settings []string
	if c.ignoresFileTransport() {
		settings = append(settings, "transport")
	}
	if c.StatePathFromFile != "" {
		settings = append(settings, "state_path")
	}
	return settings
}

// ignoresFileTransport reports whether config.toml chose a transport 2.0 no
// longer reads. An explicit "ipc" is not reported: it names the behavior every
// release now has, so there is nothing for the user to change.
func (c Config) ignoresFileTransport() bool {
	return c.TransportFromFile != "" && c.TransportFromFile != transportIPC
}

// Load parses command-line arguments, then fills credentials from environment
// variables and the dedicated [plugins.discord-rpc] Cliamp config section.
//
// The removed transport and state-path keys are read without validation: 2.0 has
// no transport to select, so any value is a leftover to report rather than a
// setting to refuse.
func Load(args []string) (Config, error) {
	socketPath, err := platform.DefaultSocketPath()
	if err != nil {
		return Config{}, err
	}
	configPath, err := platform.DefaultConfigPath()
	if err != nil {
		return Config{}, err
	}

	cfg := Config{}
	flags := flag.NewFlagSet("cliamp-rpcd", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	flags.Usage = func() {
		writeUsage(flags)
	}
	flags.BoolVar(&cfg.ShowVersion, "version", false, "print the version and exit")
	flags.BoolVar(&cfg.ShowCheck, "check", false, "probe the runtime environment, report, and exit")
	flags.BoolVar(&cfg.ShowUpdate, "update", false, "install the newest plugin release, or tag")
	flags.BoolVar(&cfg.ShowUpgrade, "upgrade", false, "install the newest daemon release, or tag, and restart the service")
	flags.BoolVar(&cfg.ShowPreflight, "preflight", false, "check whether the installed Cliamp can run this release, and exit")
	flags.StringVar(&cfg.ApplicationID, "app-id", os.Getenv("CLIAMP_DISCORD_APP_ID"), "Discord application `ID` (or CLIAMP_DISCORD_APP_ID)")
	flags.StringVar(&cfg.LogFile, "log-file", os.Getenv("CLIAMP_RPC_LOG_FILE"), "append daemon log lines to `path` instead of stderr (or CLIAMP_RPC_LOG_FILE)")
	flags.StringVar(&cfg.CliampSocket, "socket", socketPath, "Cliamp IPC socket `path`")
	flags.StringVar(&cfg.CliampConfig, "config", configPath, "Cliamp config file `path` containing Discord RPC credentials")
	flags.StringVar(&cfg.LargeImage, "large-image", envOr("CLIAMP_DISCORD_LARGE_IMAGE", "cliamp"), "Discord application asset `key`")
	flags.StringVar(&cfg.LargeText, "large-text", envOr("CLIAMP_DISCORD_LARGE_TEXT", "Cliamp"), "large image hover `text`")
	if err := flags.Parse(args); err != nil {
		return Config{}, err
	}
	given := make(map[string]bool)
	flags.Visit(func(option *flag.Flag) { given[option.Name] = true })

	rest := flags.Args()
	if len(rest) > 1 {
		return Config{}, fmt.Errorf("expected at most one release tag, got %d arguments", len(rest))
	}
	if len(rest) == 1 {
		cfg.ReleaseTag = rest[0]
	}
	if cfg.ReleaseTag != "" && !cfg.ShowUpdate && !cfg.ShowUpgrade {
		return Config{}, fmt.Errorf("release tag %q needs --upgrade or --update", cfg.ReleaseTag)
	}
	if (cfg.ShowUpdate || cfg.ShowUpgrade) && (cfg.ShowCheck || cfg.ShowVersion || cfg.ShowPreflight) {
		return Config{}, errors.New("--upgrade and --update cannot be combined with --check, --version, or --preflight")
	}
	if cfg.ShowPreflight && (cfg.ShowCheck || cfg.ShowVersion) {
		return Config{}, errors.New("--preflight cannot be combined with --check or --version")
	}

	if cfg.ApplicationID == "" {
		cfg.ApplicationID, err = readTOMLValue(cfg.CliampConfig, "plugins.discord-rpc", "app_id")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return Config{}, fmt.Errorf("read Discord RPC app ID: %w", err)
		}
	}
	cfg.LastFMAPIKey = os.Getenv("CLIAMP_DISCORD_LASTFM_API_KEY")
	if cfg.LastFMAPIKey == "" {
		cfg.LastFMAPIKey, err = readTOMLValue(cfg.CliampConfig, "plugins.discord-rpc", "lastfm_api_key")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return Config{}, fmt.Errorf("read Discord Last.fm API key: %w", err)
		}
	}
	if !given["large-image"] && os.Getenv("CLIAMP_DISCORD_LARGE_IMAGE") == "" {
		cfg.LargeImage, err = readTOMLValue(cfg.CliampConfig, "plugins.discord-rpc", "large_image")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return Config{}, fmt.Errorf("read large image asset: %w", err)
		}
		if cfg.LargeImage == "" {
			cfg.LargeImage = "cliamp"
		}
	}
	if !given["large-text"] && os.Getenv("CLIAMP_DISCORD_LARGE_TEXT") == "" {
		cfg.LargeText, err = readTOMLValue(cfg.CliampConfig, "plugins.discord-rpc", "large_text")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return Config{}, fmt.Errorf("read large image text: %w", err)
		}
		if cfg.LargeText == "" {
			cfg.LargeText = "Cliamp"
		}
	}

	if cfg.ApplicationID == "" {
		cfg.ApplicationID = DefaultApplicationID
	}
	cfg.TransportFromFile, err = readTOMLValue(cfg.CliampConfig, "plugins.discord-rpc", "transport")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("read playback transport: %w", err)
	}
	cfg.StatePathFromFile, err = readTOMLValue(cfg.CliampConfig, "plugins.discord-rpc", "state_path")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("read state file path: %w", err)
	}
	if cfg.CliampSocket == "" {
		return Config{}, errors.New("Cliamp socket path must not be empty")
	}
	return cfg, nil
}

// writeUsage prints the flag list, with each flag's default beside it. A boolean
// flag's zero value is left out rather than printed as a default, because false
// is what the flag already means when it is not given.
func writeUsage(flags *flag.FlagSet) {
	fmt.Fprintf(flags.Output(), "Usage: %s [options] [tag]\n", flags.Name())
	writer := tabwriter.NewWriter(flags.Output(), 0, 4, 2, ' ', 0)
	flags.VisitAll(func(option *flag.Flag) {
		valueName, usage := flag.UnquoteUsage(option)
		if valueName != "" {
			valueName = " " + valueName
		}
		boolean, isBoolean := option.Value.(interface{ IsBoolFlag() bool })
		defaultValue := ""
		if option.Name != "app-id" && option.DefValue != "" && !(isBoolean && boolean.IsBoolFlag()) {
			defaultValue = fmt.Sprintf(" (default %q)", option.DefValue)
		}
		fmt.Fprintf(writer, "  --%s%s\t%s%s\n", option.Name, valueName, usage, defaultValue)
	})
	_ = writer.Flush()
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

// readTOMLValue reads one key from one section of a TOML file, returning "" when
// the file or the key is absent. A quoted value is unwrapped: a basic string is
// unescaped with strconv.Unquote, and a literal string is taken verbatim, since
// Go reads '1234' as a rune literal, which is not what TOML means by it.
func readTOMLValue(path, wantedSection, wantedKey string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	section := ""
	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(rawLine)
		if name, ok := tomlSection(line); ok {
			section = name
			continue
		}
		if section != wantedSection || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found || strings.TrimSpace(key) != wantedKey {
			continue
		}
		value = trimTOMLComment(strings.TrimSpace(value))
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			if value[0] == '\'' {
				return value[1 : len(value)-1], nil
			}
			unquoted, err := strconv.Unquote(value)
			if err != nil {
				return "", fmt.Errorf("invalid %s value", wantedKey)
			}
			return unquoted, nil
		}
		return value, nil
	}
	return "", nil
}

// trimTOMLComment removes a trailing comment from a TOML value, or from a
// section header. TOML permits a # inside both basic and literal strings, so a
// quoted value is scanned to its closing quote and only an unquoted value is
// split at the first #.
//
// Stripping the comment before testing for quotes is what the caller depends on:
// requiring a quote as the final character meant `app_id = "1" # note` fell
// through as an unquoted value, kept its quotes, and failed the Discord
// handshake with a configuration error that named neither the file nor the line.
//
// A backslash escapes the next character inside a basic string, so the scan
// steps over a pair of them. A literal string has no escapes, so a backslash
// there closes nothing and must not be allowed to skip the closing quote. An
// unterminated value is returned as written, so the ordinary unquoted path
// handles it rather than this function inventing a reason of its own.
func trimTOMLComment(value string) string {
	if value == "" || (value[0] != '"' && value[0] != '\'') {
		if index := strings.IndexByte(value, '#'); index >= 0 {
			return strings.TrimSpace(value[:index])
		}
		return value
	}

	quote := value[0]
	for index := 1; index < len(value); index++ {
		if quote == '"' && value[index] == '\\' {
			index++
			continue
		}
		if value[index] == quote {
			return value[:index+1]
		}
	}
	return value
}

// tomlSection returns the section a line names, and whether the line names one
// at all. TOML allows a comment wherever whitespace is, a header included, so a
// trailing comment is removed before the closing bracket is looked for.
// Requiring the bracket to be the line's last character left the header
// unrecognised, and the section before it stayed in force: the header's own
// keys were skipped, and a like-named key in the section below was read as
// belonging to the section above.
//
// A line already ending in a bracket is left alone, since that bracket may be
// part of a quoted name and only the comment is this function's to remove.
func tomlSection(line string) (string, bool) {
	if !strings.HasPrefix(line, "[") {
		return "", false
	}
	header := line
	if !strings.HasSuffix(header, "]") {
		header = trimTOMLComment(header)
	}
	if !strings.HasSuffix(header, "]") {
		return "", false
	}
	return strings.TrimSpace(header[1 : len(header)-1]), true
}
