// Command cliamp-rpcd mirrors Cliamp playback into a Discord Rich Presence
// activity. It is the daemon half of the pair; the WebAssembly plugin ships
// from the plugin directory.
package main

// This file wires the process together. Configuration is read once at startup,
// and the process then either answers and exits (--version, --check,
// --preflight), installs a release and exits (--upgrade, --update), or runs until
// it is interrupted, clearing the activity on its way out.
//
// It is also the one place that decides where a running daemon's log lines go.
// --log-file is opened here in append mode, and the standard logger follows it,
// so the line a failed Run reports lands in the same file as the run's own
// lines. An empty --log-file leaves both on stderr.
//
// The two log.Fatal calls below stay on the standard library's logger, because
// neither is a component's line: the first reports a configuration that would
// not parse, read before there is a daemon to attribute anything to, and the
// second reports a Run that has already returned, which leaves the process
// itself as the only thing to name.
//
// The explicit stop() before os.Exit in each answer-or-install path is
// load-bearing. os.Exit skips deferred calls, so the deferred stop() never runs
// on those paths, and deleting an explicit one because the defer looks like it
// covers the case is the exact mistake this paragraph exists to prevent.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/config"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/daemon"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/platform"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/version"
)

func main() {
	platform.RemoveOwnStaleBackup()
	cfg, err := config.Load(os.Args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if cfg.ShowVersion {
		fmt.Println(version.Number)
		return
	}
	if cfg.ShowCheck {
		code := daemon.Check(ctx, cfg)
		stop()
		os.Exit(code)
	}
	if cfg.ShowPreflight {
		code := daemon.Preflight(ctx, cfg)
		stop()
		os.Exit(code)
	}

	if cfg.ShowUpdate || cfg.ShowUpgrade {
		code := daemon.Update(ctx, cfg)
		stop()
		os.Exit(code)
	}

	var output io.Writer = os.Stderr
	if cfg.LogFile != "" {
		file, err := daemon.OpenLog(cfg.LogFile)
		if err != nil {
			log.Fatalf("open log file: %v", err)
		}
		defer file.Close()
		output = file
		log.SetOutput(file)
	}

	if err := daemon.Run(ctx, cfg, output); err != nil {
		log.Fatal(err)
	}
}
