// Package daemon coordinates Cliamp event subscriptions, artwork, and Discord IPC.
package daemon

// This file is how the daemon is put together: the production resolver
// newResolver assembles, and Run, which names the source it is about to read and
// hands the loop its dependencies. The loop itself is in run.go.

import (
	"context"
	"io"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/artwork"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/config"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/diag"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/discord"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/release"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/tracklink"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/version"
)

// presenceRefresh is how often Discord is told the same thing again. Discord
// drops an activity that is not re-sent, so a playing track is republished on
// this interval even when nothing about it changed.
const presenceRefresh = 15 * time.Second

// Run constructs production dependencies and blocks until cancellation.
//
// The line it logs at startup names the source it is about to read, which is the
// first thing to check when nothing shows up on Discord.
//
// It also starts the release check, which is the one thing this process logs that
// is not about the environment it found: it reports a newer release once per
// distinct tag, and says nothing at all while this one is current. That check runs
// on a goroutine of its own rather than in the loop, because it asks about the
// release and not about the track, and a GitHub that is slow or absent must not be
// able to delay a presence update.
//
// It takes the writer rather than a Logger because it is where the components
// are named. Each logger is built here with the name its lines will carry into
// the journal, so a component is attributed in one place rather than by
// whichever caller happened to construct it.
func Run(ctx context.Context, cfg config.Config, w io.Writer) error {
	logger := diag.New(w, "daemon")
	logStartup(logger, cfg)
	go watchReleases(ctx, release.New(), releaseInterval, logger)
	return run(
		ctx, cfg,
		discord.NewClient(cfg.ApplicationID, diag.New(w, "discord")),
		newResolver(cfg),
		logger,
		diag.New(w, "cliamp"),
		time.Now,
		presenceRefresh,
	)
}

// logStartup writes the lines that describe the configuration the daemon is
// about to run with: the source it will read, an override the plugin cannot
// see, the deprecations 2.0 will remove, and a missing Last.fm key.
//
// It exists apart from Run so the lines can be tested without constructing
// Discord or starting the release check. It runs once, before the loop, which
// is what keeps a deprecation note from repeating per event.
func logStartup(logger diag.Logger, cfg config.Config) {
	switch cfg.Transport {
	case config.TransportFile:
		logger.Printf("starting cliamp-rpcd %s (state file: %s)", version.Number, cfg.StatePath)
	default:
		logger.Printf("starting cliamp-rpcd %s (Cliamp IPC: %s)", version.Number, cfg.CliampSocket)
	}
	if warning := cfg.TransportWarning(); warning != "" {
		logger.Printf("%s", warning)
	}
	for _, note := range cfg.DeprecationNotes() {
		logger.Printf("%s", note)
	}
	if cfg.LastFMAPIKey == "" {
		logger.Printf("Last.fm lookups disabled: plugins.discord-rpc.lastfm_api_key is empty, so MusicBrainz supplies the pages and the residue covers")
	}
}

// newResolver builds the artwork resolver the daemon runs with. It is a
// function rather than a literal inside Run so a test can hold the assembled
// resolver — the wiring is what decides which tiers exist, and a literal inside
// a constructor that dials Discord is a wiring nothing can check.
func newResolver(cfg config.Config) artwork.Resolver {
	return artwork.Resolver{
		Derived:     tracklink.Artwork,
		Player:      &artwork.Player{Socket: cfg.CliampSocket},
		SoundCloud:  artwork.NewSoundCloud(),
		LastFM:      artwork.NewLastFM(cfg.LastFMAPIKey),
		MusicBrainz: artwork.NewMusicBrainz(),
	}
}
