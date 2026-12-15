# Cliamp Discord RPC Plugin

Discord Rich Presence for [Cliamp](https://www.cliamp.stream/). The plugin hands
playback snapshots to the `cliamp-rpcd` daemon, which forwards them to the local
Discord desktop client. The current Cliamp release, 2.5, loads the Lua plugin.
Cliamp 3, the next major release, loads the WebAssembly plugin and is not out
yet. Both publish the same snapshot over the same retained IPC topic, so the
daemon is the same either way.

![Cliamp Discord Rich Presence](https://github.com/user-attachments/assets/f16ed6b7-052d-4bd3-b5a3-cdfc8fb64ff5)

> [!NOTE]
> This project is currently developed and tested only on Linux. Prebuilt daemon
> releases are available for `x86_64`/`amd64` and `aarch64`/`arm64`.

This README covers using the plugin: install, run, configure, troubleshoot.
Building and internals live under [`docs/`](docs/) —
[Building from source](docs/building.md), [Architecture](docs/architecture.md),
and [Releasing](docs/releasing.md) for maintainers.

---

## Contents

- [Compatibility](#compatibility)
- [Prerequisites](#prerequisites)
- [Install from release](#install-from-release)
  - [Install the plugin](#install-the-plugin)
  - [Install the daemon](#install-the-daemon)
  - [Uninstall](#uninstall)
- [Start and verify](#start-and-verify)
- [Configuration](#configuration)
  - [Set it up from Cliamp](#set-it-up-from-cliamp)
  - [Add exact pages and images with Last.fm](#add-exact-pages-and-images-with-lastfm-optional)
  - [Use a custom Discord application](#use-a-custom-discord-application)
  - [Choose the playback transport](#choose-the-playback-transport)
- [Use it](#use-it)
  - [Ask the plugin what it is doing](#ask-the-plugin-what-it-is-doing)
  - [Hide presence or open the diagnostics screen](#hide-presence-or-open-the-diagnostics-screen)
- [Keep it running](#keep-it-running)
  - [Update an installed copy](#update-an-installed-copy)
  - [Optional systemd user service](#optional-systemd-user-service)
- [Troubleshooting](#troubleshooting)
  - [Discord activity does not appear](#discord-activity-does-not-appear)
  - [Cliamp rejects the subscription or plugin publishing fails](#cliamp-rejects-the-subscription-or-plugin-publishing-fails)
  - [The service fails immediately](#the-service-fails-immediately)
  - [Nothing appears with the file transport](#nothing-appears-with-the-file-transport)
- [How it works](#how-it-works)

---

## Compatibility

The Lua plugin and the `file` transport are deprecated. 1.x still installs and
honors them; 2.0 removes both, because Cliamp 3 loads WebAssembly plugins only
and publishes playback over IPC only. If you are on Cliamp 2.x or on
`transport = "file"`, this is the release line to stay on deliberately, and
[the 2.0 plan](https://github.com/fazaimron27/cliamp-plugin-discord-rpc/issues/159)
is where the removal is tracked. Starting with 1.18 the daemon logs a warning
for each legacy setting it still honors, and `--check` reports the same warning
on its `config` line.

Which half of the plugin you install depends on the Cliamp version you run, and
on whether that version is a release or a Cliamp 3 build:

- **Cliamp 3 (unreleased):** install the WebAssembly plugin from this
  repository. Cliamp 3 loads `discord-rpc.wasm` and ignores `discord-rpc.lua`.
  The WebAssembly plugin supports the default `ipc` transport only. Until Cliamp
  3 ships, this path is for builds of the official `main` branch.
- **Cliamp 2.x (current release):** install the Lua plugin from this repository.
  Cliamp 2 loads `discord-rpc.lua` and ignores the WebAssembly file. 2.5 is the
  latest release, and this is also the default `ipc` transport. This is the last
  major line to carry the Lua half.
- **Cliamp v1.x:** install the Lua plugin and set
  [`transport = "file"`](#choose-the-playback-transport). The plugin writes a
  state document instead of publishing one, so it asks nothing of Cliamp beyond
  `cliamp.fs`, and the daemon reads that document. 2.0 removes this transport.

The plugin API the default transport needs — retained plugin events published
over IPC — first shipped in Cliamp v2. No v1 release carries it, so on a v1
build the `ipc` transport cannot work at all, and no setting makes it. Cliamp 3
adds WebAssembly plugins and removes the Lua loader, so the split is both the
major version and the file type the player loads. That release has not shipped
yet, so 2.x remains the released line and the Lua plugin is still the one most
users install.

The loader change is not this project's assumption. bjarneo, the Cliamp author,
submitted
[issue #104](https://github.com/fazaimron27/cliamp-plugin-discord-rpc/issues/104),
which announces that Cliamp 3 loads WebAssembly plugins and ignores the Lua
file, and asks for the port.

Either way, the plugin and the daemon must be on the same release line. What the
default transport requires of Cliamp, and what a v1 build answers instead, is in
[Architecture](docs/architecture.md#pubsub-contract).

### Migrate an installed plugin to a Cliamp 3 build

When you move to Cliamp 3 (the next major release, not out yet), it ignores the
Lua file a 2.x install left behind. Install the WebAssembly file under the same
ID, which keeps the `[plugins.discord-rpc]` configuration: it names the section,
not the file that reads it.

```sh
# only if a WebAssembly copy is already installed
cliamp plugins remove discord-rpc
cliamp plugins install fazaimron27/cliamp-plugin-discord-rpc@v1.17.3
```

Cliamp 3 does not list or remove the old Lua file, because its plugin directory
contains only WebAssembly files; leave that file where it is or delete it by
hand. The install keeps the same ID, so it reads the existing
`[plugins.discord-rpc]` section and data store. If you run
with `transport = "file"` from a v1 install, remove that key before starting a
Cliamp 3 build, because the WebAssembly plugin publishes only over IPC. See
[Choose the playback transport](#choose-the-playback-transport).

---

## Prerequisites

- A Cliamp 3 build for the WebAssembly plugin, or the released Cliamp 2.x for
  the Lua plugin, on your `PATH` as `cliamp`. Cliamp 3 is the next major release
  and is not out yet; build it from the official
  [`main`](https://github.com/bjarneo/cliamp/tree/main) branch with the
  [build recipe](docs/building.md#build-cliamp-from-main). A v1 build can use
  the Lua plugin with the `file` transport instead.
- The Discord desktop client, signed in. Discord in a web browser does not expose
  the local IPC socket Rich Presence uses.
- `curl`, `gh`, `sha256sum`, `tar`, and `systemctl` when installing from a
  release.

The daemon and Discord must run in the same desktop user session. The supplied
service is a systemd *user* service and needs no root access.

No Discord Developer Portal registration and no Last.fm API key are required. The
community-maintained Cliamp Discord application is used by default, with its
static artwork; cover art comes from the player, from provider thumbnails, from
SoundCloud's own oEmbed document, and from MusicBrainz, and an optional Last.fm
key adds exact pages and its own images.

---

## Install from release

This path installs the plugin through Cliamp and downloads the published
`v1.17.3` daemon. Go is not required. To build from source instead, see
[Building from source](docs/building.md).

### Install the plugin

```sh
# A Cliamp 3 build reads the WebAssembly file; Cliamp 2.x reads the Lua file
cliamp plugins install fazaimron27/cliamp-plugin-discord-rpc@v1.17.3
```

The tag carries both files, so the same command installs the WebAssembly plugin
on a Cliamp 3 build and the Lua plugin on the released Cliamp 2.x. Cliamp 2 does
not use the WebAssembly file.

A Cliamp 3 build downloads `discord-rpc.wasm` from the repository root and asks
you to approve its SHA-256 and permissions. The WebAssembly plugin requests no
permissions. Cliamp 2 downloads `discord-rpc.lua` instead; if your build
installs without prompting, approve it with:

```sh
cliamp plugins trust discord-rpc
```

Review the source, SHA-256 hash, declared permissions, and filesystem access
shown by Cliamp before approving it. Restart Cliamp after installation.

### Install the daemon

```sh
curl -fsSL https://raw.githubusercontent.com/fazaimron27/cliamp-plugin-discord-rpc/v1.17.3/install.sh | sh
```

This command downloads code and executes it. To review the installer first:

```sh
curl -fsSL -o install.sh https://raw.githubusercontent.com/fazaimron27/cliamp-plugin-discord-rpc/v1.17.3/install.sh
less install.sh
sh install.sh
rm install.sh
```

The installer:

- Detects `amd64` or `arm64`.
- Downloads the matching archive from the
  [v1.17.3 release](https://github.com/fazaimron27/cliamp-plugin-discord-rpc/releases/tag/v1.17.3).
- Verifies the archive's GitHub Actions provenance attestation, bound to this repository's release workflow.
- Verifies the archive against the published SHA-256 checksum.
- Installs `cliamp-rpcd` to `~/.local/bin`.
- Installs `cliamp-rpcd.service` as a systemd user service.
- Reloads the systemd user manager without starting the daemon.

The user service is installed but deliberately left disabled and inactive. The
installer prints both installed paths and does not start the daemon.

Reinstalling over a daemon that is already running leaves the old binary in
memory, so restart it: `systemctl --user restart cliamp-rpcd.service` for the
service, or stop and start it in the terminal.

To install a specific version or use custom destinations, download the script
first and pass options to it. Run `sh install.sh --help` for details.

### Uninstall

To remove only the daemon and service, run the uninstaller:

```sh
curl -fsSL https://raw.githubusercontent.com/fazaimron27/cliamp-plugin-discord-rpc/v1.17.3/uninstall.sh | sh
```

To review the uninstaller first, download it with `curl -fsSL -o uninstall.sh`,
inspect it, then run `sh uninstall.sh`.

The uninstaller stops and disables the user service if it is active, removes the
daemon and unit file, and preserves the Cliamp plugin and configuration. Use
`--bin-dir` and `--service-dir` if you installed to custom locations.

---

## Start and verify

1. Start the Discord desktop client and sign in.
2. Start or restart Cliamp and play a track.
3. Run the daemon manually:

```sh
~/.local/bin/cliamp-rpcd
```

A successful startup looks like this:

```text
$ cliamp-rpcd
2026/08/14 15:29:59 starting cliamp-rpcd 1.17.3 (Cliamp IPC: /home/user/.config/cliamp/cliamp.sock)
2026/08/14 15:30:14 subscribed to Cliamp playback events over IPC v2
2026/08/14 15:30:18 connected to Discord at /run/user/1000/discord-ipc-0
```

The first line reports the daemon's release. The subscription line confirms the
plugin-to-daemon event stream, and the Discord line confirms the local Rich
Presence connection. A playing track should then appear on your Discord profile.

While a track plays, Cliamp's status line names what the plugin sent to the
daemon, `Broadcasting to Discord: Artist - Track (Album)`, for 20 seconds or
until another status message replaces it. The album appears only when the track
has one. The line is the plugin's feedback, not a second copy of the card
Discord shows.

Keep this terminal open while using the daemon and press `Ctrl+C` to stop it.
Pausing or stopping playback clears the activity, and the daemon reconnects on
its own if Cliamp or Discord is restarted.

With [`transport = "file"`](#choose-the-playback-transport), the first line
names the state document instead of the socket and the second reads `watching
for Cliamp state in <path>`: the daemon is reading the document rather than
subscribing to it. That transport belongs to the Lua plugin on Cliamp v1; the
WebAssembly plugin for Cliamp 3 builds publishes only over IPC.

Run `~/.local/bin/cliamp-rpcd --help` for all daemon options, `--version` to
print the release and exit, `--check` to probe the environment before starting,
`--upgrade` to install a newer daemon release, or `--upgrade --update` to
install both halves.

If the daemon logs a warning that the plugin and daemon versions do not match,
the two halves came from different release lines. The warning names the half that
is behind and prints the command that updates it, so follow that line. For
reference:

- **The plugin is behind.** Install it at the daemon's version, which the warning
  names. The installed copy goes first: Cliamp's `plugins install` refuses a
  plugin that is already there, and a plugin that reported a version is by
  definition already installed.

  ```sh
  cliamp plugins remove discord-rpc
  cliamp plugins install fazaimron27/cliamp-plugin-discord-rpc@v1.17.3
  ```

- **The daemon is behind.** This is the usual state when you build the daemon
  from source and run it behind an already-updated plugin. Rebuild it
  ([Building from source](docs/building.md)), or install the released daemon,
  then restart it:

  ```sh
  curl -fsSL https://raw.githubusercontent.com/fazaimron27/cliamp-plugin-discord-rpc/v1.17.3/install.sh | sh
  ```

Only the major and minor components are compared, so a patch difference stays
silent. A plugin old enough to omit its version is not warned about at all.

---

## Configuration

Nothing has to be configured for normal use. When you do want to change
something, the keys live in Cliamp's existing `~/.config/cliamp/config.toml`,
in their own section, and every one of them is optional:

```toml
[plugins.discord-rpc]
transport = "ipc"      # ipc (default); file is for the Lua plugin on Cliamp 1
# lastfm_api_key = ""  # optional: exact Last.fm pages and images
# app_id = ""          # your own Discord application ID
# large_image = ""     # your own Discord application asset key
# large_text = ""      # hover text under that image
# state_path = "/home/user/.local/share/cliamp/rpc-state.json"   # file transport only
```

The `transport` and `state_path` keys belong to the Lua plugin. The WebAssembly
plugin on a Cliamp 3 build always publishes over IPC, so leave `transport` unset
or set it to `ipc`.

### Set it up from Cliamp

Cliamp can edit the four daemon settings itself, without opening `config.toml`:

```sh
cliamp setup plugins.discord-rpc
```

The form covers the application ID, the optional Last.fm key, and the large
image's asset key and hover text. Saving writes only those four keys into
`[plugins.discord-rpc]`; `transport`, `state_path`, `enabled`, comments, and
every unrelated section are left as they were. Restart the daemon afterwards so
it reads the new values.

The Last.fm key is an ordinary field, not a secret one. Cliamp's secret fields
live in the credential store and require the plugin to hold the `credentials`
permission, which this plugin does not request; `cliamp-rpcd` reads
`config.toml` and cannot see that store. Keep the file readable only by your
user, as Cliamp already expects.

Restart Cliamp after changing any of them. The daemon reads this file once, at
startup, and never again, so restart that half too:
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
**Last.fm Pro** subscription for `track.getInfo`, the method this daemon uses.
A key without Pro is not a broken setup: `--check` reports
`Last.fm error 33: Pro Required - ...`, the journal reports the same
failure, and the card falls through to the keyless sources.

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
Command-line and environment overrides are also supported; run
`cliamp-rpcd --help` for details.

### Choose the playback transport

Snapshots leave both plugins over Cliamp's IPC broker by default. The `file`
transport exists for the **Lua plugin on Cliamp v1**, whose plugin API has no
`p:publish()`. The WebAssembly plugin for Cliamp 3 builds does not implement it.

If you carried `transport = "file"` through an upgrade to a Cliamp 3 build,
remove the key and restart Cliamp. The WebAssembly plugin logs an error and
publishes nothing while the key is set, and the daemon keeps watching a document
nothing writes.

On Cliamp v1, the Lua plugin reads this key and so does the daemon, from the
same `config.toml`, so one setting moves both halves and neither has to be told
what the other chose:

```toml
[plugins.discord-rpc]
transport = "file"
```

Nothing else changes on v1: artwork, version reporting, and pause/stop behavior
work the same way, and the daemon still clears the activity when Cliamp quits —
the plugin stops writing its heartbeat, so the document stops counting as live.

`state_path` is where that document lives, and it is the one key with no
command-line or environment equivalent: a path that reached only the daemon
would leave the plugin writing somewhere else. The daemon watches the document's
directory, and treats a document whose heartbeat has stopped as a dead Cliamp
after `--max-age` — 45 seconds by default, which tolerates two missed beats.

---

## Use it

### Ask the plugin what it is doing

A Cliamp 3 build can run the plugin's own commands, which report what the daemon
sees before any of it reaches Discord:

```sh
cliamp plugins call discord-rpc status
cliamp plugins call discord-rpc check
```

`status` prints the release, the transport, the current player status, whether a
snapshot could be published, the last successful publish, and the last error:

```text
plugin        1.17.3
transport     ipc
status        playing
publishable   yes
last publish  2026-12-13T05:30:00Z
last error    none
```

`check` prints the same facts as passing or failing lines and ends in a verdict,
which is easier to scan after changing a setting:

```text
transport     ok (ipc)
status        ok (playing)
snapshot      ok (publishable)
last publish  2026-12-13T05:30:00Z
last error    ok (none)
result        ok (ok)
```

`publishable   no` names why: an unsupported transport, an unreadable player, or
no player state at all. The plugin keeps the last result in Cliamp's plugin store
so it survives a restart; the record holds no track title, artist, album, or file
path. These commands belong to the WebAssembly plugin on a Cliamp 3 build; the
Lua plugin on Cliamp 2.x has no commands.

### Hide presence or open the diagnostics screen

The WebAssembly plugin binds two keys:

- `Alt+D` hides or restores the Discord card. Hiding publishes a stopped
  snapshot, so the card disappears at once; showing publishes the current track.
  The choice is stored in Cliamp's plugin store and survives a restart. If that
  store cannot be read, the plugin logs the failure once and keeps publishing,
  because a transient store error must not silence the card.
- `Alt+S` opens a diagnostics screen with the current track, the presence state,
  the transport, the publish result, and the last error.

Both bindings need permissions, so the trust prompt changes when you upgrade to a
release that has them: it now lists `keymap` and `ui`. A changed plugin file needs
fresh approval anyway, because the player checks its bytes and permissions
against `plugins/.trust.json`:

```sh
cliamp plugins trust discord-rpc
```

The keys belong to the WebAssembly plugin on a Cliamp 3 build; the Lua plugin on
Cliamp 2.x has neither.

---

## Keep it running

### Update an installed copy

`cliamp-rpcd --update` installs the newest release — the daemon, its unit, and the
Cliamp plugin — and restarts the service if it was running. It names the release
it installs before it starts:

```sh
cliamp-rpcd --update           # the newest release
cliamp-rpcd --update v1.17.3   # a version you name, including a reinstall
```

`cliamp-rpcd --upgrade` installs the daemon half only. It is the same download,
verification, and restart, without the plugin step:

```sh
cliamp-rpcd --upgrade          # the newest daemon release
cliamp-rpcd --upgrade v1.17.3  # a version you name
```

The command is split because the two halves need different things: the daemon
installs from a verified archive, while the plugin needs a running Cliamp and the
trust approval that comes with installing a wasm module. 2.0 changes `--update`
to mean the plugin half alone. To install both halves on either line, name both
flags, which keeps that meaning in 1.x and in 2.0:

```sh
cliamp-rpcd --upgrade --update # both halves, daemon first
```

1.18's `--update` still installs both and prints a note naming that combined
command. Update notes for 1.17.x teach the same spelling.

It installs forward only. Nothing keeps the binary being replaced, so a tag older
than the running release is refused rather than installed, and there is no command
that goes back: an older release is only reachable from GitHub, by hand.

`--update` installs the plugin at the tag it names. The `v1.17.3` tag carries
`discord-rpc.wasm`, so a reinstall of that tag also fetches the WebAssembly
plugin on a Cliamp 3 build.

Run it from your own shell, not from inside the service: the unit runs with
`ProtectHome=read-only` and cannot write the binary it would be replacing, so an
update started from there fails. That refusal is the hardening working.

The command installs the release's own published installer, so what it downloads
is verified against the workflow attestation and the published checksum exactly
as a manual install is. The plugin half is installed by the Cliamp that owns the
daemon's socket, not by whichever `cliamp` is first on `PATH`: a Cliamp 3 build
and a released 2.x build install different plugin formats under the same ID. If
no player is running, it falls back to `cliamp` on `PATH`; if that is missing
too, it installs the daemon half, prints the two plugin commands for you to
run, and exits non-zero — the two halves would otherwise be left on different
release lines.

If a player is running and supports it, the install is followed by a plugin
reload. Cliamp 3 keeps the loaded module in memory, so without one the file on
disk can be the new release while the player still runs the old one; a failed
reload prints a warning and leaves the install in place. Cliamp 2.x has no
reload command, so a failed reload there is expected and is not reported.

Separately from that comparison, the daemon asks GitHub once a day whether a newer
release of this project exists, and logs a line the first time it sees one. That
line compares all three components, so a patch release is reported there even
though the mismatch warning stays quiet about it, and it names the way to act on
it: `cliamp-rpcd --upgrade --update`. A machine that is offline logs the failed
check once and then stays quiet until it can reach GitHub again. `--check`
reports the same answer as its last line, and never fails because of it.

### Optional systemd user service

The installer leaves the unit installed, disabled, and stopped. To run the
daemon automatically in your desktop session instead of keeping it in a
terminal, enable it — this starts it now and at every login:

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
to that session: Cliamp's IPC socket, the state document, and the Discord client
it reports to. Started at boot it would come up before any of them and have
nothing to mirror, so the unit does not ask for `loginctl enable-linger`.
Turning that on by hand buys a daemon that sits there reconnecting to a Discord
client nobody has started yet.

---

## Troubleshooting

Start with the built-in diagnostic. It probes each transport for real and reports
what it found:

```sh
~/.local/bin/cliamp-rpcd --check
```

```text
cliamp-rpcd 1.17.3

transport ok    ipc, from the default
cliamp    ok    subscribed to plugin.discord-rpc.playback at /home/user/.config/cliamp/cliamp.sock over IPC v2
plugin    ok    plugin v1.17.3 matches daemon v1.17.3
discord   fail  Discord IPC unavailable: dial unix /run/user/1000/discord-ipc-0: connect: no such file or directory
last.fm   ok    the API key was accepted
config    ok    /home/user/.config/cliamp/config.toml
```

The line above is the Discord-absent case, which the first entry below covers.
`--check` exits with status 1 when Cliamp or Discord is unreachable, so it can
gate a start:

```sh
cliamp-rpcd --check && systemctl --user start cliamp-rpcd.service
```

Artwork, plugin-version, and `release` lines report `warn` without failing the
command: the daemon runs without artwork, treats version skew as a warning rather
than an error, and treats both a newer release and a GitHub it could not reach as
things to know rather than things broken. It makes exactly one connection to each
half, plus one request to GitHub for the `release` line, and never publishes an
activity, so running it does not disturb your Discord presence.

The `transport` line is the one to read first when nothing appears: it names the
transport in use and where that value came from. A `warn` there means the daemon
and the plugin are reading different settings, which from Discord's side looks
exactly like a broken Cliamp.

### Discord activity does not appear

- Confirm the Discord desktop client is running under the same Linux user.
- If using a custom application, confirm `app_id` exactly matches its Discord
  Application ID.
- Check the daemon log with `journalctl --user -u cliamp-rpcd -f`.
- Restart Discord if it was opened after the daemon; the daemon will reconnect.

### Cliamp rejects the subscription or plugin publishing fails

The daemon speaks Cliamp's IPC protocol 3 and protocol 2, and needs the retained
plugin event pub/sub API. Protocol 3 is what a Cliamp 3 build serves; protocol 2
is what the released 2.x line serves, including 2.5. The daemon logs the exact
rejection, so start with:

```sh
journalctl --user -u cliamp-rpcd -n 20
```

`invalid_version` means the running `cliamp` executable predates the version 2
IPC cutover. `unknown operation` or a missing `publish` means it predates the
retained plugin event pub/sub merge. In both cases rebuild `cliamp` from the
official [`main`](https://github.com/bjarneo/cliamp/tree/main) branch
([build recipe](docs/building.md#build-cliamp-from-main)), reinstall the plugin
for that Cliamp major version, and restart Cliamp. If you want to stay on an
older tagged Cliamp v1 release, use the Lua plugin with the
[`file` transport](#choose-the-playback-transport) instead, which needs no
pub/sub API.

On a Cliamp 3 build, confirm which file the player loaded and what the plugin
logged:

```sh
cliamp plugins list
cliamp plugins permissions discord-rpc
cliamp plugins logs discord-rpc
```

`discord-rpc.wasm` must be installed and approved. A `transport "file" is not
supported` line means the `[plugins.discord-rpc]` section still carries the v1
setting; remove it and restart Cliamp. A Lua file left beside the WebAssembly
file is ignored by Cliamp 3.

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

The built-in Application ID is used unless a custom value is supplied. Last.fm
is optional: without a key the card still takes the YouTube thumbnail, the cover
Cliamp holds for Spotify and Mixcloud, and a MusicBrainz page and album-level
cover for the music tracks no provider covers.

### Nothing appears with the file transport

The `cliamp` line of `--check` reads the state document, so it says what the run
loop cannot: why a document that exists is not being used.

```text
transport ok    file, from the config file
cliamp    fail  no state document at /home/user/.local/share/cliamp/rpc-state.json, so Cliamp is not running or the plugin is not writing one
```

- **No document.** Cliamp has not run since `transport = "file"` was added, or
  the plugin was not restarted after it. Restart Cliamp, then play something.
- **A document that cannot be read.** The report names the reason. A schema this
  daemon does not know means the two halves came from different releases, and
  the `plugin` line usually says which half is behind.
- **A document last written a while ago.** The plugin has stopped writing its
  heartbeat, so Cliamp has quit or crashed; the daemon has already cleared the
  activity and is waiting for the next document. If Cliamp is still running, the
  plugin's write is failing, which it logs to Cliamp's own log.

`--check` also reports a state path that differs from the default when
`state_path` sets one, so a difference between the two lines is a setting the
two halves do not share: the plugin writes the default path unless the same key
reaches it in `[plugins.discord-rpc]`.

---

## How it works

The plugin hands the daemon a complete playback snapshot whenever Cliamp starts,
changes track, changes playback state, seeks, or quits. The daemon resolves
album artwork from the playback path, from Cliamp itself, and through Last.fm
and MusicBrainz, then updates Discord over its local IPC socket. A Cliamp 3
build runs the WebAssembly plugin; the released Cliamp 2.x runs the Lua plugin.
Both produce the same payload.

By default those snapshots travel over Cliamp's IPC broker, and the subscription
doubles as the liveness signal: pausing or stopping clears activity, and an
unclean Cliamp exit closes the stream and clears activity immediately. The Lua
plugin on Cliamp v1 can use `transport = "file"` instead, writing a state
document the daemon watches, with a heartbeat standing in for the connection.
Nothing is written to disk unless that transport is selected.

Live radio gets its current song from the station's stream metadata. When a
station row has no track title or artist, that metadata fills the empty line;
the card follows it as the station changes songs, and a livestream shows no
progress bar because there is no end to count down to. Cliamp 2.5 exposes
neither the stream title nor the live flag, so the Lua plugin leaves both out
and publishes a static track description instead.

The contract behind all of it — the snapshot's fields, the document's schema,
package responsibilities, and failure behavior — is in
[Architecture](docs/architecture.md).
