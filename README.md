# Cliamp Discord RPC Plugin

Discord Rich Presence for [Cliamp](https://www.cliamp.stream/). On a Cliamp
build with plugin local IPC support, the plugin is a single WebAssembly module
that talks to the local Discord desktop client through Cliamp's permission-gated
`ipc:` byte stream and fetches optional artwork through Cliamp's `http` service.
There is no daemon, user service, or native binary to install: install it with
`cliamp plugins install` and keep using Cliamp. Cliamp 2.x and Cliamp's Lua
plugin are no longer supported.

The retained-snapshot path and `cliamp-rpcd` daemon remain as a fallback where a
Cliamp build accepts the plugin manifest but does not expose or allow the local
IPC capability at runtime. Older Cliamp builds that reject the `ipc:` permission
cannot load this plugin manifest; they should stay on the 2.2 release line and
its daemon-based install.

![Cliamp Discord Rich Presence](https://github.com/user-attachments/assets/f16ed6b7-052d-4bd3-b5a3-cdfc8fb64ff5)

> [!NOTE]
> The daemonless plugin runs wherever a Cliamp build exposes the local IPC and
> HTTP host services and Discord exposes its local socket or named pipe
> (Linux, Windows, and macOS). The fallback `cliamp-rpcd` daemon is developed and
> tested on Linux and Windows; its macOS runtime and installer are tested in CI,
> but no Mac hardware has run the daemon against a live Discord client. Prebuilt
> releases cover Linux (`x86_64`/`amd64`, `aarch64`/`arm64`), Windows
> (`x86_64`/`amd64`), and macOS (`x86_64`/`amd64`, `arm64`).

Upgrading from 1.x? The [migration guide](docs/migrating-to-2.0.md) is the short
version: upgrade Cliamp, reinstall the plugin, remove two keys, and use the new
update command.

This README covers using the plugin: install, run, configure, troubleshoot.
Building and internals live under [`docs/`](docs/) —
[Building from source](docs/building.md),
[Installing on Windows](docs/installing-windows.md),
[Installing on macOS](docs/installing-macos.md),
[Architecture](docs/architecture.md), and
[Releasing](docs/releasing.md) for maintainers.

---

## Contents

- [Prerequisites](#prerequisites)
- [Install](#install)
  - [Install the plugin](#install-the-plugin)
  - [Daemon fallback path](#daemon-fallback-path)
  - [Uninstall](#uninstall)
- [Start and verify](#start-and-verify)
- [Configuration](#configuration)
  - [Set it up from Cliamp](#set-it-up-from-cliamp)
  - [Add exact pages and images with Last.fm](#add-exact-pages-and-images-with-lastfm-optional)
  - [Use a custom Discord application](#use-a-custom-discord-application)
- [Use it](#use-it)
  - [Ask the plugin what it is doing](#ask-the-plugin-what-it-is-doing)
  - [Hide presence or open the diagnostics screen](#hide-presence-or-open-the-diagnostics-screen)
- [Keep it running](#keep-it-running)
  - [Update the plugin](#update-the-plugin)
  - [Daemon fallback updates](#daemon-fallback-updates)
  - [Optional user service](#optional-user-service)
- [Troubleshooting](#troubleshooting)
  - [Discord activity does not appear](#discord-activity-does-not-appear)
  - [This plugin needs Cliamp with local IPC support](#this-plugin-needs-cliamp-with-local-ipc-support)
  - [The plugin has not published yet](#the-plugin-has-not-published-yet)
  - [This release needs Cliamp 3](#this-release-needs-cliamp-3)
  - [The service is installed but not started](#the-service-is-installed-but-not-started)
  - [The service fails immediately](#the-service-fails-immediately)
- [How it works](#how-it-works)

---

## Prerequisites

- A Cliamp build with plugin local IPC support: it must accept `ipc:<pattern>`
  manifest permissions and expose the `ipc.connect`, `ipc.read`, `ipc.write`, and
  `ipc.close` host calls. The plugin also uses the `http` host service for
  optional artwork lookups. A released Cliamp 3 build that predates this
  capability rejects the manifest; see
  [Daemon fallback path](#daemon-fallback-path). To build a suitable Cliamp, see
  [Building from source](docs/building.md).
- A matching entry in `[plugins] allowed_ipc` in `~/.config/cliamp/config.toml`,
  as shown under [Install the plugin](#install-the-plugin). Approval at install
  is the first check; the allowlist is the second.
- The Discord desktop client, signed in. Discord in a web browser does not
  expose the local IPC socket Rich Presence uses.

The daemonless plugin needs only `cliamp`; it installs no binary, service, or
`curl` step. The fallback `cliamp-rpcd` daemon has its own prerequisites:
`curl`, `gh`, `sha256sum`, `tar`, and `systemctl` on Linux, or the base-system
`shasum` and `launchctl` on macOS. Whichever path runs must share the desktop
user session with Discord, and the fallback user service needs no root access.

Windows uses the same plugin install as every other platform. The fallback daemon
has a per-user logon Scheduled Task instead of a systemd unit; see
[Installing on Windows](docs/installing-windows.md) for the zip, `install.ps1`,
and task commands. macOS uses the same `install.sh` as Linux for the fallback
daemon but a per-user launchd agent; see
[Installing on macOS](docs/installing-macos.md).

No Discord Developer Portal registration and no Last.fm API key are required.
The community-maintained Cliamp Discord application is used by default, with its
static artwork; cover art comes from the player, from provider thumbnails, from
SoundCloud's own oEmbed document, and from MusicBrainz, and an optional Last.fm
key adds exact pages and its own images.

---

## Install

### Install the plugin

Install the single WebAssembly module through Cliamp. Go is not required, and
nothing is downloaded outside Cliamp:

```sh
cliamp plugins install fazaimron27/cliamp-plugin-discord-rpc@v2.2.0
```

Cliamp downloads `discord-rpc.wasm`, shows its SHA-256 and declared permissions,
and asks for approval. The plugin requests:

- `keymap` for the two key bindings and `ui` for the diagnostics screen;
- `http` for optional Last.fm, SoundCloud, and MusicBrainz/Cover Art Archive
  artwork lookups;
- `ipc:<pattern>` permission for the Discord IPC endpoints it may open. The
  manifest lists the exact patterns for the runtime and temp roots
  (`$XDG_RUNTIME_DIR`, `$TMPDIR`, `$TMP`, `$TEMP`, `/tmp`), including the
  Flatpak, Snap, and `discord` subdirectories, plus the direct
  `discord-ipc-*` pattern used for the Windows named pipe.

Because local IPC is a raw byte stream, Cliamp prints a high-risk warning and
shows every exact `ipc:` pattern before approval. The approved patterns are
stored with the trust record; adding a pattern on an update requires fresh
approval. Cliamp still refuses its own `cliamp.sock`, `.pid`, and `.lock`
files, and the plugin owns all Discord handshake, framing, request, and
reconnect logic.

Cliamp's second local IPC check is the user allowlist. Add a matching entry
under `[plugins]` in `~/.config/cliamp/config.toml`, merging it with any
existing `[plugins]` section:

```toml
[plugins]
allowed_ipc = ["$XDG_RUNTIME_DIR/discord-ipc-*"]
```

On macOS use `$TMPDIR/discord-ipc-*`; on Windows use the TOML literal string
`'\\.\pipe\discord-ipc-*'`. For a Flatpak, Snap, or other Discord layout in a
runtime or temp subdirectory, add the matching pattern from the approval
prompt without its `ipc:` prefix, for example
`"$XDG_RUNTIME_DIR/app/com.discordapp.Discord/discord-ipc-*"`. The manifest
permission always carries the `ipc:` prefix (the manifest includes
`ipc:discord-ipc-*` plus rooted grants for subdirectory layouts), while
`allowed_ipc` entries use the path pattern with or without that prefix. Cliamp
reads the allowlist only at startup, so fully quit and restart it after editing
`config.toml`; `cliamp plugins reload` does not reload the allowlist.

Approve to install, add the allowlist entry, then restart Cliamp so the running
player loads the module and allowlist. On a Cliamp build that rejects the
`ipc` permission, see [Daemon fallback path](#daemon-fallback-path).

### Daemon fallback path

Cliamp builds that do not know the `ipc:` permission reject this plugin
manifest before loading it, so they cannot use the single-artifact daemonless
path. Use the 2.2 release line for those hosts. The plugin also keeps the
retained-snapshot fallback for a host that accepts the manifest but lacks or
refuses the local IPC capability at runtime; in that case it logs
`local IPC unavailable, using cliamp-rpcd` and expects the daemon.

On the fallback path, one command installs the daemon and its user service, and
can install the plugin and start the service in the same run. Linux gets a
systemd user unit, macOS a launchd agent; on Windows, download the zip and run
`install.ps1` instead. See the platform pages for those service commands.

```sh
curl -fsSL https://raw.githubusercontent.com/fazaimron27/cliamp-plugin-discord-rpc/v2.2.0/install.sh | sh
```

That is the default: the binary and the unit are written, and nothing is started
or enabled. Add the flags below on the same command to do more. Because a pipe
is not a terminal, the plugin flags need `--yes` when they are passed this way:

```sh
# daemon, plugin, and a service started for this session
curl -fsSL https://raw.githubusercontent.com/fazaimron27/cliamp-plugin-discord-rpc/v2.2.0/install.sh \
  | sh -s -- --with-plugin --yes --start
```

With `sh install.sh`, run from a terminal, `--with-plugin` without `--yes` lets
Cliamp ask for approval by hand.

This command downloads code and executes it. To review the installer first:

```sh
curl -fsSL -o install.sh https://raw.githubusercontent.com/fazaimron27/cliamp-plugin-discord-rpc/v2.2.0/install.sh
less install.sh
sh install.sh
rm install.sh
```

The installer:

- Detects `amd64` or `arm64`.
- Downloads the matching archive from the
  [v2.2.0 release](https://github.com/fazaimron27/cliamp-plugin-discord-rpc/releases/tag/v2.2.0).
- Verifies the archive's GitHub Actions provenance attestation, bound to this
  repository's release workflow.
- Verifies the archive against the published SHA-256 checksum.
- Runs the archive's own `--preflight` before replacing anything. A Cliamp that
  cannot load this release aborts the install with the found player named, and
  the installed binary and unit are left as they were. A machine with no Cliamp
  yet passes, so the daemon can be installed before the player.
- Installs `cliamp-rpcd` to `~/.local/bin`.
- On Linux, writes `cliamp-rpcd.service` to the systemd user directory and
  reloads the user manager. On macOS, stages `cliamp-rpcd.plist` outside
  `~/Library/LaunchAgents`, so a bare install does not start at login.

The optional flags:

| Flag | Effect |
| --- | --- |
| `--with-plugin` | Installs `discord-rpc.wasm` from the same verified archive through the running Cliamp, then asks it to reload. Cliamp prints the declared permissions and asks for approval. |
| `--start` | Starts the user service now. It stays disabled (Linux) or staged (macOS), so it does not start at login. |
| `--enable` | Starts the user service now and enables it at login. Not implied by `--start`. |
| `--yes` | Approves the plugin trust without prompting. Required with `--with-plugin` when stdin is not a terminal. |
| `--version VERSION` | Installs a named release instead of the current one. |
| `--bin-dir DIR`, `--service-dir DIR` | Install somewhere other than the defaults. |

A bare install prints the commands it did not run, including the plugin install
and the service commands, so nothing happens by surprise. Reinstalling over a
daemon that is already running leaves the old binary in memory, so restart it:
`systemctl --user restart cliamp-rpcd.service` for the Linux service,
`launchctl kickstart -k gui/$(id -u)/com.fazaimron27.cliamp-rpcd` for the macOS
agent, or stop and start it in the terminal.

Run `sh install.sh --help` for the full list.

### Uninstall

To remove the plugin, run:

```sh
cliamp plugins remove discord-rpc
```

If you installed the fallback daemon path, remove the daemon and service with the
uninstaller:

```sh
curl -fsSL https://raw.githubusercontent.com/fazaimron27/cliamp-plugin-discord-rpc/v2.2.0/uninstall.sh | sh
```

To review the uninstaller first, download it with `curl -fsSL -o uninstall.sh`,
inspect it, then run `sh uninstall.sh`.

The uninstaller stops and disables the user service if it is active, removes the
daemon and service definition, and preserves the Cliamp plugin, configuration,
and playback state. On macOS it boots out the agent and removes both the staged
and login copies. Use `--bin-dir` and `--service-dir` if you installed to custom
locations.

---

## Start and verify

1. Start the Discord desktop client and sign in.
2. Start or restart Cliamp and play a track.
3. Ask the plugin what it sees:

```sh
cliamp plugins call discord-rpc status
cliamp plugins call discord-rpc check
```

The first successful publish logs `Broadcasting to Discord: Artist - Track
(Album)` in Cliamp's status line for 20 seconds, or until another status message
replaces it. The album appears only when the track has one. The line is the
plugin's feedback, not a second copy of the card Discord shows. A playing track
should then appear on your Discord profile. Pausing or stopping playback clears
the activity, and the plugin reconnects to Discord on its own if Discord is
restarted.

There is no daemon process to keep open on this path. If the plugin logs
`local IPC unavailable, using cliamp-rpcd`, it fell back to the fallback daemon
contract; check the local IPC permission and follow the
[troubleshooting section](#this-plugin-needs-cliamp-with-local-ipc-support).

### Daemon verification

If you installed the fallback daemon, start it manually instead of relying on the
service:

```sh
~/.local/bin/cliamp-rpcd
```

A successful startup looks like this:

```text
$ cliamp-rpcd
2026/08/14 15:29:59 starting cliamp-rpcd 2.2.0 (Cliamp IPC: /home/user/.config/cliamp/cliamp.sock)
2026/08/14 15:30:14 subscribed to Cliamp playback events over IPC v3
2026/08/14 15:30:18 connected to Discord at /run/user/1000/discord-ipc-0
```

The first line reports the daemon's release. The subscription line confirms the
plugin-to-daemon event stream, and the Discord line confirms the local Rich
Presence connection. Keep this terminal open while using the daemon and press
`Ctrl+C` to stop it. The daemon reconnects on its own if Cliamp or Discord is
restarted.

Run `~/.local/bin/cliamp-rpcd --help` for all daemon options, `--version` to
print the release and exit, `--check` to probe the environment before starting,
`--preflight` to check that the installed Cliamp can run this release,
`--upgrade` to install a newer daemon release, `--update` to install the plugin,
or `--upgrade --update` to install both halves.

If the daemon logs a warning that the plugin and daemon do not pair, the two
halves came from different release lines. The warning names the half that is
behind and prints the commands that replace it, so follow that line. `--check`
reports the same pairing and names the command due for each half:

- **The plugin is behind.** `cliamp-rpcd --update` installs the plugin at the
  daemon's release and asks the running player to reload it.
- **The daemon is behind.** `cliamp-rpcd --upgrade` installs the newer daemon
  and restarts the unit.
- **The halves are on different major lines.** No update to either half repairs
  that pair, because the plugin and daemon contract changed; `--check` fails and
  names `cliamp-rpcd --upgrade --update`, which installs a matched pair.

Only the major and minor components are compared, so a patch difference stays
silent. A plugin old enough to omit its version is not warned about at all.

---

## Configuration

Nothing has to be configured for normal use. When you do want to change
something, the keys live in Cliamp's existing `~/.config/cliamp/config.toml`,
in their own section, and every one of them is optional:

```toml
[plugins.discord-rpc]
# lastfm_api_key = ""  # optional: exact Last.fm pages and images
# app_id = ""          # your own Discord application ID
# large_image = ""     # your own Discord application asset key
# large_text = ""      # hover text under that image
```

The `transport` and `state_path` keys from 1.x are read but ignored: 2.0 has no
second transport. Remove both; until they are gone the fallback daemon logs that
they are ignored, and `--check` reports the same on its `config` line.

### Set it up from Cliamp

Cliamp can edit the four plugin settings itself, without opening `config.toml`:

```sh
cliamp setup plugins.discord-rpc
```

The form covers the application ID, the optional Last.fm key, and the large
image's asset key and hover text. Saving writes only those four keys into
`[plugins.discord-rpc]`; `enabled`, comments, and every unrelated section are
left as they were. Restart Cliamp afterwards so the plugin reads the new values.

The Last.fm key is an ordinary field, not a secret one. Cliamp's secret fields
live in the credential store and require the plugin to hold the `credentials`
permission, which this plugin does not request; the fallback daemon also reads
`config.toml` and cannot see that store. Keep the file readable only by your
user, as Cliamp already expects.

Restart Cliamp after changing any of them. The daemonless engine reads the
configuration when it starts and the daemon reads its file once at startup, so
if you are using the fallback daemon restart that half too:
`systemctl --user restart cliamp-rpcd.service` if it runs as a service, or stop
and start it if it is running in a terminal. The sections below cover each key.

### Add exact pages and images with Last.fm (optional)

The card works with no key: MusicBrainz supplies a keyless catalog fallback for
music tracks, described below. A Last.fm key adds exact Last.fm pages and the
images Last.fm holds, and is the only source that covers a podcast episode.

Create a Last.fm API key from the
[API account page](https://www.last.fm/api/account/create), then add it to the
dedicated plugin section, either by hand or through
`cliamp setup plugins.discord-rpc`:

```toml
[plugins.discord-rpc]
lastfm_api_key = "YOUR_LASTFM_API_KEY"
```

Only the API key is needed. Do not add the Last.fm shared secret.

Since 1 December 2026 Last.fm requires the key's owner to have an active
**Last.fm Pro** subscription for `track.getInfo`, the method this plugin uses.
A key without Pro is not a broken setup: the plugin's diagnostics or the fallback
daemon's `--check` report `Last.fm error 33: Pro Required - ...`, the logs carry
the same failure, and the card falls through to the keyless sources.

The key adds two things:

- **Exact Last.fm track and artist pages.** The lookup reports the track's own
  Last.fm page and its artist's, which the card links to.
- **Artwork for the tracks no other source covers,** including podcast
  episodes, which MusicBrainz does not catalog.

Without a key the card still gets:

- the YouTube thumbnail derived from the playback path;
- the cover Cliamp holds for a Spotify or Mixcloud track;
- the track's own cover from SoundCloud's public oEmbed document, when the
  playback path is a SoundCloud track;
- a MusicBrainz recording and artist page, and an album-level Cover Art Archive
  image, for a music track no provider page covers — a local file, a radio
  stream, or a provider that publishes no public cover.

MusicBrainz is matched by artist and title, so an obscure or differently titled
track may find nothing and the card keeps the static asset. Its cover is the
album's rather than the track's, which is why the player's own image and
SoundCloud's own cover always win when they can be published, and why
MusicBrainz stays the fallback rather than the first choice.

Where no exact page exists, the track button falls back to a MusicBrainz
recording search, which needs no key. So without one, a local music track still
offers a working search button and a clickable artist, while a Spotify, YouTube
or SoundCloud track is linked in full — its page, its artist, and its button all
point at that service. A Tidal, Yandex Music, Qobuz, NetEase or Mixcloud track
keeps its page and its button, and leaves the artist to the catalog — Last.fm's
exact page when a key resolves one, and MusicBrainz's page or search otherwise.

Both lookups are skipped entirely when the provider already supplies both links
and the card has artwork — most Spotify and YouTube tracks — because neither
catalog could then change anything the card renders. A key is contacted only for
the tracks that still need it.

The terms each service supplies its data under are recorded in
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

The providers Cliamp offers, and what the card does with each:

| Provider | Artwork | Track link | Artist link |
| --- | --- | --- | --- |
| Spotify | from Cliamp | provider page | provider search |
| YouTube | video thumbnail | provider page | provider search |
| YouTube Music | video thumbnail | provider page | provider search |
| SoundCloud | SoundCloud oEmbed | provider page | provider search |
| Tidal | from Cliamp | provider page | catalog |
| Yandex Music | from Cliamp | provider page | catalog |
| NetEase | from Cliamp | provider page | catalog |
| Mixcloud | from Cliamp | provider page | catalog |
| Local | MusicBrainz | — | catalog |
| Podcasts | Last.fm only | — | catalog |
| Radio | MusicBrainz | — | catalog |
| Navidrome | MusicBrainz | — | catalog |
| Lyrion | MusicBrainz | — | catalog |
| Plex | MusicBrainz | — | catalog |
| Jellyfin | MusicBrainz | — | catalog |
| Emby | MusicBrainz | — | catalog |
| Audiobookshelf | MusicBrainz | — | catalog |
| Qobuz | from Cliamp | provider page | catalog |

`from Cliamp` is the cover the snapshot carries, `video thumbnail` is derived
from the video id, and `SoundCloud oEmbed` is the track's own cover read from
the provider's public document; none needs a key. `MusicBrainz` means the
player's own cover when Cliamp can publish it, a SoundCloud track's own cover
for SoundCloud, then Last.fm's image when a key resolves one, then an
album-level Cover Art Archive image; `Last.fm only` is a podcast episode, which
MusicBrainz does not catalog. In a link column, `catalog` is
Last.fm's exact page when a key resolves one, then MusicBrainz's exact page or
its search, so the artist stays linkable without a key; `provider search` is the
service's own search for the artist's name. A dash means that provider's path is
published nowhere at all: a local file has no public page, a podcast episode and
a radio stream have no stable identity, and the self-hosted servers resolve
their streams through URLs that carry a live credential. `Radio` covers Cliamp's
built-in channels as well as your own stations. `YouTube (All)` is Cliamp's
third YouTube choice and needs no row of its own: it lists every playlist,
music and video alike, where YouTube and YouTube Music keep to one kind each,
and all three hand the same video URL to the card.

### Use a custom Discord application

To replace the community-maintained default Discord application, create an
application in the
[Discord Developer Portal](https://discord.com/developers/applications), copy
its Application ID, and upload a square Rich Presence art asset named `cliamp`.
Then configure the override:

```toml
[plugins.discord-rpc]
app_id = "YOUR_DISCORD_APPLICATION_ID"
```

Newly uploaded Discord assets can take several minutes to become available.
On the fallback daemon path, command-line and environment overrides are also
supported; run `cliamp-rpcd --help` for details.

---

## Use it

### Ask the plugin what it is doing

Cliamp can run the plugin's own commands, which report what the plugin sees
before any of it reaches Discord:

```sh
cliamp plugins call discord-rpc status
cliamp plugins call discord-rpc check
```

`status` prints the release, the current player status, whether a snapshot could
be published, the last successful publish, and the last error:

```text
plugin        2.2.0
status        playing
publishable   yes
last publish  2026-12-13T05:30:00Z
last error    none
```

`check` prints the same facts as passing or failing lines and ends in a verdict,
which is easier to scan after changing a setting:

```text
status        ok (playing)
snapshot      ok (publishable)
last publish  2026-12-13T05:30:00Z
last error    ok (none)
result        ok (ok)
```

`publishable   no` names why: an unreadable player, or no player state at all.
The plugin keeps the last result in Cliamp's plugin store so it survives a
restart; the record holds no track title, artist, album, or file path.

### Hide presence or open the diagnostics screen

The plugin binds two keys:

- `Alt+D` hides or restores the Discord card. Hiding clears the activity, so
  the card disappears at once (on the fallback path it publishes a stopped
  snapshot); showing publishes the current track. The choice is stored in
  Cliamp's plugin store and survives a restart. If that store cannot be read,
  the plugin logs the failure once and keeps publishing, because a transient
  store error must not silence the card.
- `Alt+S` opens a diagnostics screen with the current track, the presence state,
  the publish result, and the last error.

The bindings need `keymap` and `ui`, and the card transport and optional
artwork add `http` and the `ipc:<pattern>` grants, so the trust prompt lists all
of them and highlights the local IPC patterns. A changed plugin file or
permission list needs fresh approval, because the player checks its bytes and
permissions against `plugins/.trust.json`; installing or updating asks for it,
and `cliamp plugins trust discord-rpc` re-approves an installed one.

---

## Keep it running

### Update the plugin

The daemonless plugin has no process or service to keep running: its presence
lives and reconnects while Cliamp runs, and clearing activity happens before
Cliamp exits. Update it through Cliamp:

```sh
cliamp plugins update discord-rpc
```

If the new release changed the permission list, Cliamp shows the exact `ipc:`
patterns again and asks for fresh approval before loading it. Restart Cliamp or
run `cliamp plugins reload discord-rpc` when prompted.

### Daemon fallback updates

`cliamp-rpcd --upgrade` replaces the daemon and restarts the unit if it was
running. It names the release it installs before it starts:

```sh
cliamp-rpcd --upgrade           # the newest daemon release
cliamp-rpcd --upgrade v2.2.0   # a version you name, including a reinstall
```

`cliamp-rpcd --update` installs the plugin half alone. It resolves the newest
release the same way, then installs through the Cliamp that owns the daemon's
socket, asks that player to reload, and never downloads a daemon:

```sh
cliamp-rpcd --update            # the newest plugin release
```

Name both flags to install both halves, daemon first:

```sh
cliamp-rpcd --upgrade --update  # both halves, daemon first
```

The command is split because the halves need different things: the daemon
installs from a verified archive and restarts a unit, while the plugin needs a
running Cliamp and the trust approval that comes with installing a wasm module.
In 1.18 `--update` still meant both halves; 2.0 gives each half its own command,
and `--upgrade --update` means both on either line.

`--update` refuses a target on a release line other than the running daemon's
and names the combined command, because a plugin from another line would leave
the daemon paired with something it cannot use. `--upgrade` prints a note naming
`cliamp-rpcd --update` when the plugin it left behind is older than the release
it just installed; that note is not a failure.

Both flags install forward only. Nothing keeps the binary being replaced, so a
tag older than the running release is refused rather than installed, and there
is no command that goes back: an older release is only reachable from GitHub, by
hand.

Run it from your own shell, not from inside the service: the unit runs with
`ProtectHome=read-only` and cannot write the binary it would be replacing, so an
update started from there fails. That refusal is the hardening working.

The command installs the release's own published installer, so what it downloads
is verified against the workflow attestation and the published checksum exactly
as a manual install is. The plugin half is installed by the Cliamp that owns the
daemon's socket, not by whichever `cliamp` is first on `PATH`.

Separately from that comparison, the daemon asks GitHub once a day whether a
newer release of this project exists, and logs a line the first time it sees
one. That line compares all three components, so a patch release is reported
there even though the mismatch warning stays quiet about it, and it names
`cliamp-rpcd --upgrade`. A machine that is offline logs the failed check once
and then stays quiet until it can reach GitHub again. `--check` reports the same
answer as its last line, and never fails because of it.

### Optional user service

This service belongs to the fallback daemon path and has nothing to run on the
daemonless path. On Linux it is a systemd user unit; on macOS it is a launchd
agent, and
[Installing on macOS](docs/installing-macos.md) has the `launchctl` commands.

The installer leaves the unit installed, disabled, and stopped unless `--start`
or `--enable` was passed. To run the daemon automatically in your desktop
session instead of keeping it in a terminal, enable it — this starts it now and
at every login:

```sh
systemctl --user enable --now cliamp-rpcd.service
```

Check it, and follow what it logs:

```sh
systemctl --user status cliamp-rpcd.service
journalctl --user -u cliamp-rpcd.service -f
```

Restart it after changing the configuration or replacing the binary:

```sh
systemctl --user restart cliamp-rpcd.service
```

Stop it, either for now or so it no longer starts at your next login:

```sh
systemctl --user stop cliamp-rpcd.service
systemctl --user disable --now cliamp-rpcd.service
```

The unit is started by your login session rather than at boot, and is ordered
after `graphical-session.target` on purpose. Everything the daemon needs belongs
to that session: Cliamp's IPC socket and the Discord client it reports to.
Started at boot it would come up before either of them and have nothing to
mirror, so the unit does not ask for `loginctl enable-linger`. Turning that on
by hand buys a daemon that sits there reconnecting to a Discord client nobody
has started yet.

---

## Troubleshooting

On the daemonless path, ask the plugin and read its log first:

```sh
cliamp plugins call discord-rpc check
cliamp plugins logs discord-rpc
```

If the fallback daemon is installed, its built-in diagnostic probes each half for
real and reports what it found:

```sh
~/.local/bin/cliamp-rpcd --check
```

```text
cliamp-rpcd 2.2.0

cliamp    ok    subscribed to plugin.discord-rpc.playback at /home/user/.config/cliamp/cliamp.sock over IPC v3
plugin    ok    plugin v2.2.0 matches daemon v2.2.0
discord   fail  Discord IPC unavailable: dial unix /run/user/1000/discord-ipc-0: connect: no such file or directory
last.fm   ok    the API key was accepted
config    ok    /home/user/.config/cliamp/config.toml
release   ok    v2.2.0 is the newest release
```

The line above is the Discord-absent case, which
[Discord activity does not appear](#discord-activity-does-not-appear) covers.
`--check` exits with status 1 when Cliamp or Discord is unreachable, or when the
plugin is from another major line, so it can gate a start:

```sh
cliamp-rpcd --check && systemctl --user start cliamp-rpcd.service
```

Artwork, plugin-version skew, a newer release, and a GitHub it could not reach
all report `warn` without failing the command: the daemon runs without artwork,
and the rest are things to know rather than things broken. It makes exactly one
connection to each half, plus one request to GitHub for the `release` line, and
never publishes an activity, so running it does not disturb your Discord
presence.

### Discord activity does not appear

- Confirm the Discord desktop client is running under the same user session.
- Confirm the plugin is installed, approved, enabled, and loaded:
  `cliamp plugins list`, `cliamp plugins permissions discord-rpc`, and
  `cliamp plugins logs discord-rpc`.
- If using a custom application, confirm `app_id` exactly matches its Discord
  Application ID.
- On the daemonless path, check that the player has granted the `ipc:` patterns
  and that `[plugins] allowed_ipc` in `~/.config/cliamp/config.toml` has an
  entry matching Discord's actual endpoint (for example
  `["$XDG_RUNTIME_DIR/discord-ipc-*"]` on Linux), then restart Cliamp. The
  approval output lists the exact manifest patterns. Also confirm Discord's
  socket or named pipe exists in one of the declared roots. `ipc allowlist
  required` in the log or `last error` means the allowlist is missing or does
  not match, and `cliamp plugins reload` does not reload it. If the plugin log
  says `local IPC unavailable, using cliamp-rpcd`, it is on the daemon fallback.
- On the fallback path, check the daemon log with
  `journalctl --user -u cliamp-rpcd -f`, and restart the daemon after starting
  Discord; it reconnects on its own.

### This plugin needs Cliamp with local IPC support

A Cliamp build that predates plugin local IPC support rejects this manifest
during install or scan with an error naming the `ipc` permission (for example
`unknown or duplicate permission` or `ipc permission needs a pattern`). That
build cannot run this artifact even though the plugin keeps a daemon fallback:
the manifest is validated before the guest starts.

On such a build, use the 2.2 release line's plugin and `cliamp-rpcd` daemon. If
a newer Cliamp accepts the manifest but the plugin reports `ipc allowlist
required` or logs `local IPC unavailable, using cliamp-rpcd`, add a matching
`[plugins] allowed_ipc` entry and restart Cliamp, approve the `ipc:` patterns
or reinstall the plugin, then make sure the fallback daemon is running if you
want the snapshot fallback. A host that returns `unknown host method
"ipc.connect"` or `ipc:<pattern> permission required` is describing that same
missing or unapproved capability.

### The plugin has not published yet

The `plugin` line warns `no retained snapshot, so the plugin version is
unknown`, or `Cliamp closed the subscription before sending a snapshot`. Both
mean the daemon subscribed and nothing has published since: the plugin is not
installed, not trusted, or not loaded by the running player.

```sh
cliamp plugins list
cliamp plugins permissions discord-rpc
cliamp plugins logs discord-rpc
```

`discord-rpc.wasm` must be installed, approved, and enabled. Approve a changed
file with `cliamp plugins trust discord-rpc`, enable a disabled one with
`cliamp plugins enable discord-rpc`, then restart Cliamp and play a track. A
daemon with no snapshot to read reports the plugin's version from the retained
topic only, so this line is the first thing to fix.

### This release needs Cliamp 3

This check belongs to the fallback daemon installer. `--preflight`, and the
installer that runs it, refuses a player that cannot load
this release:

```text
fail: /home/user/.local/bin/cliamp is not Cliamp 3; this release needs Cliamp 3 or newer, so install it before enabling the plugin
```

That is a Cliamp 2.x player, or a v3 executable that is really v2 behind the
same name. Upgrade Cliamp, check that `command -v cliamp` resolves the new
binary, and rerun. Nothing was installed or replaced when the installer refused.

A Cliamp 3 player with no plugin installed yet passes the preflight, which is
what lets the daemon be installed first.

### The service is installed but not started

A bare install writes the unit and starts nothing, and prints the commands it
did not run. On macOS the agent is staged and `--enable` is the step that moves
it into `~/Library/LaunchAgents`. On Linux, start it for this session, or start
it now and at every login:

```sh
systemctl --user start cliamp-rpcd.service
systemctl --user enable --now cliamp-rpcd.service
```

### The service fails immediately

The unit is set to `Restart=on-failure` with `RestartSec=3`, so a daemon that
exits with an error is brought back three seconds later. A configuration mistake
therefore shows up as a service that keeps cycling rather than one that stops.
Run the daemon in the foreground to see the error directly:

```sh
systemctl --user stop cliamp-rpcd.service
~/.local/bin/cliamp-rpcd
```

Once the cause is fixed, `systemctl --user restart cliamp-rpcd.service` picks it
up. If systemd has given up after repeated failures and left the unit failed,
clear that first with `systemctl --user reset-failed cliamp-rpcd.service`.

If the log says `Cliamp IPC response version 2, want 3`, or Cliamp answers
`invalid_version` or `unknown operation`, the player is not Cliamp 3. The daemon
speaks protocol 3 only; 2.0 removed the protocol 2 fallback, the Lua plugin, and
the file transport. Install Cliamp 3, then install the plugin again at this
release's tag.

---

## How it works

On a Cliamp build with local IPC support, the WebAssembly plugin runs the whole
presence path inside Cliamp's sandbox. It discovers Discord's local Unix socket
or Windows named pipe, opens a raw byte stream through Cliamp's permission-gated
`ipc:` host service, performs the Discord handshake and framing itself, and
sends `SET_ACTIVITY` updates for the current track. Optional Last.fm, SoundCloud,
and MusicBrainz artwork lookups go through Cliamp's `http` host service. Every
piece of work is incremental and driven by a single host timer, so no guest
callback blocks on Discord or a slow network request, and Cliamp closes the
plugin's connections when the plugin stops, reloads, or quits. Pausing or
stopping clears the activity, hiding clears it immediately, and Discord
reconnects are handled by the plugin's own backoff loop. There is no daemon,
service, or second process.

The fallback keeps the retained-snapshot architecture. The plugin hands the
`cliamp-rpcd` daemon a complete playback snapshot whenever Cliamp starts,
changes track, changes playback state, seeks, or quits; the daemon resolves
artwork and updates Discord. Snapshots travel over Cliamp's IPC broker, and the
subscription doubles as the liveness signal: an unclean Cliamp exit closes the
stream and clears activity immediately. On a host that accepts the manifest but
lacks the local IPC capability at runtime, the plugin logs the fallback and
publishes snapshots instead.

Live radio gets its current song from the station's stream metadata. When a
station row has no track title or artist, that metadata fills the empty line;
the card follows it as the station changes songs, and a livestream shows no
progress bar because there is no end to count down to.

The contract behind all of it — the snapshot's fields, package responsibilities,
and failure behavior — is in [Architecture](docs/architecture.md).
