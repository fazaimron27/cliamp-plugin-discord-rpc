# Installing on macOS

The daemon runs on macOS 12 (Monterey) or newer, on both Apple Silicon and
Intel. It uses the same WebAssembly plugin as the Linux install and talks to
Cliamp over the same AF_UNIX socket. The difference is the service model: macOS
gets a per-user launchd agent instead of a systemd user unit.

These instructions cover the daemon fallback archive. On a Cliamp build with
plugin local IPC support, install only the WebAssembly plugin through Cliamp —
there is no daemon, launchd agent, or native executable to install. Older Cliamp
builds that reject the `ipc:` manifest permission should stay on the 2.2
release line and use this fallback daemon path.

This page covers the release archive. For a source checkout, see
[Building from source](building.md).

## Requirements

- macOS 12 or newer, on `arm64` or `x86_64`.
- Cliamp 3 or newer as `cliamp` when you want the plugin installed by the
  installer, on a build that accepts the plugin's manifest permissions. Older
  Cliamp builds reject the `ipc:` permission and need the 2.2 release line. The
  daemon can be installed before the player exists.
- The Discord desktop client, signed in, in the same user session.
- `gh` when the installer downloads the archive itself; it uses
  `gh attestation verify` before unpacking. This is not needed when you
  download the tarball yourself.
- The base-system `curl`, `tar`, `shasum`, and `launchctl`. No Homebrew
  package is required.

No administrator rights are required. The agent belongs to the current user and
runs only while that user is logged in.

## Download and install

Download the tarball for your Mac from the release page and unpack it:

```sh
version=v2.2.0
case "$(uname -m)" in
  arm64) arch=arm64 ;;
  x86_64) arch=amd64 ;;
esac
curl -fL -o "cliamp-rpc.tar.gz" \
  "https://github.com/fazaimron27/cliamp-plugin-discord-rpc/releases/download/${version}/cliamp-plugin-discord-rpc_${version}_darwin_${arch}.tar.gz"
tar -xzf cliamp-rpc.tar.gz
cd "cliamp-plugin-discord-rpc_${version}_darwin_${arch}"
```

The tarball contains `cliamp-rpcd`, `discord-rpc.wasm`, `install.sh`,
`uninstall.sh`, and `README.md`, all in one directory named after the archive.
Keep that directory together: `install.sh` looks for the executable beside
itself and, when it finds it, installs from the unpacked archive instead of
downloading anything.

Review the installer the same way you would on Linux:

```sh
less install.sh
```

Then install. A bare run writes the executable and stages the agent, and starts
nothing:

```sh
sh install.sh
```

The default directory is `~/.local/bin`. The agent is staged at
`~/.local/share/cliamp-rpcd/cliamp-rpcd.plist` and is not copied into
`~/Library/LaunchAgents`, so it does not start at your next login.

### Verify the download

If you downloaded the tarball yourself, the installer treats it as local input
and does not verify it. Compare its SHA-256 with the line for it in the
release's `checksums.txt`, or verify the GitHub Actions provenance:

```sh
shasum -a 256 cliamp-plugin-discord-rpc_v2.2.0_darwin_arm64.tar.gz
gh attestation verify cliamp-plugin-discord-rpc_v2.2.0_darwin_arm64.tar.gz \
  --repo fazaimron27/cliamp-plugin-discord-rpc
```

When `install.sh` downloads the archive itself, it does both checks before
unpacking.

## Flags

| Flag | Effect |
| --- | --- |
| `--with-plugin` | Installs `discord-rpc.wasm` from the same archive through Cliamp 3. Cliamp prints the declared permissions and asks for approval. |
| `--start` | Bootstraps the staged agent for this session. It is not copied to the login directory. |
| `--enable` | Copies the agent to `~/Library/LaunchAgents` and bootstraps it. Not implied by `--start`. |
| `--yes` | Approves the plugin trust without prompting. Required with `--with-plugin` when stdin is not a terminal. |
| `--version VERSION` | Installs a named release instead of the current one. |
| `--bin-dir DIRECTORY` | Installs somewhere other than the default. |
| `--service-dir DIRECTORY` | Stages the agent somewhere other than the default. |

A bare install prints the commands it did not run, including the `launchctl`
bootstrap and the `--with-plugin` hint, so nothing starts by surprise.

The login directory is separate on purpose. launchd loads every agent in
`~/Library/LaunchAgents` at login, so an agent written there is enabled by its
presence. Staging it elsewhere keeps a bare install install-only, and `--enable`
is the step that both copies it into the login directory and starts it now.

## The agent and its log

The agent runs `cliamp-rpcd` with `RunAtLoad` and `KeepAlive`, so launchd starts
it after login and restarts it if it exits. There is no terminal, so its output
goes to a log file:

```sh
tail -30 ~/Library/Logs/cliamp-rpcd.log
```

Useful commands:

```sh
launchctl print "gui/$(id -u)/com.fazaimron27.cliamp-rpcd"
launchctl kickstart -k "gui/$(id -u)/com.fazaimron27.cliamp-rpcd"
launchctl bootout "gui/$(id -u)/com.fazaimron27.cliamp-rpcd"
```

`launchctl print` answers with the job and its last exit status. `kickstart -k`
restarts the process in place, which is what `--upgrade` runs after installing a
release.

## Install the plugin

If you did not pass `--with-plugin`, install the plugin on its own:

```sh
cliamp plugins install fazaimron27/cliamp-plugin-discord-rpc@v2.2.0
```

Cliamp downloads `discord-rpc.wasm`, shows its SHA-256 and permissions, and
asks for approval. On a Cliamp build with local IPC support the prompt also
prints a high-risk warning with every exact `ipc:<pattern>` grant; approve it to
enable the daemonless path, and expect fresh approval if a later release changes
those patterns.

The manifest approval is only the first check. Add the matching user allowlist
entry under `[plugins]` in `~/.config/cliamp/config.toml` and restart Cliamp:

```toml
[plugins]
allowed_ipc = ["$TMPDIR/discord-ipc-*"]
```

If Discord uses a subdirectory layout, add the corresponding pattern from the
approval prompt without its `ipc:` prefix. `cliamp plugins reload` does not
reload the allowlist. A second install reports that the plugin already exists;
remove it first with `cliamp plugins remove discord-rpc` to reinstall.

## Keep it running

The daemon itself performs both update halves:

```sh
cliamp-rpcd --check            # Cliamp, plugin, config, and Discord
cliamp-rpcd --update           # the plugin only
cliamp-rpcd --upgrade          # the daemon only
cliamp-rpcd --upgrade --update # both, the daemon first
```

`--upgrade` fetches the release's `install.sh`, runs it with `sh`, and then
restarts the agent with `launchctl kickstart -k` when it is loaded. A staged
agent that was never bootstrapped is left stopped, and the release install is
still a success. An archive installed by `--upgrade` keeps the `--bin-dir` of
the running install.

## Uninstall

Run the archive's uninstaller. The installed directory does not keep a copy, so
download and unpack the archive again if you no longer have it, then:

```sh
sh uninstall.sh
```

With custom directories:

```sh
sh uninstall.sh --bin-dir ~/bin --service-dir ~/cliamp-rpcd
```

The uninstaller boots out the agent, removes both the staged and login copies,
and removes the executable. It preserves the plugin, the configuration, the log
file, and playback state. To remove the plugin as well:

```sh
cliamp plugins remove discord-rpc
```

## Gatekeeper

The daemon and the scripts are not code-signed or notarized. A tarball fetched
with `curl` is not given the quarantine attribute, so Gatekeeper does not block
it; a copy downloaded through a browser may be quarantined, and macOS will say
it cannot verify the app. Use **Open Anyway** in **System Settings > Privacy &
Security** only after verifying the archive against `checksums.txt` or the
attestation above. A Developer ID certificate and notarization would remove
that prompt; until then, the checksum and the provenance are the evidence.

## Troubleshooting

- **The daemon does not start at login.** Check that
  `~/Library/LaunchAgents/cliamp-rpcd.plist` exists; a bare install stages the
  agent without copying it there. Rerun `sh install.sh --enable`.
- **`launchctl bootstrap` says the service is already loaded.** It was started
  earlier in this session. Use
  `launchctl kickstart -k "gui/$(id -u)/com.fazaimron27.cliamp-rpcd"` to
  restart it instead.
- **Discord activity does not appear.** Confirm Discord and the daemon run in
  the same user session, and that `TMPDIR` names a directory Discord also scans
  for its socket. launchd sets it; a daemon started from a shell inherits that
  shell's value.
- **The daemon cannot find Cliamp.** Cliamp's socket defaults to
  `~/.config/cliamp/cliamp.sock`. If you set `CLIAMP_CONFIG_DIR`, the daemon
  needs the same value.
- **A stale daemon keeps running after an update.** The agent restarts on
  `--upgrade`, but a daemon started by hand is not the agent's to stop. Stop it
  and start it again.
