# Cliamp Discord RPC Plugin

Discord Rich Presence for [Cliamp](https://www.cliamp.stream/). The plugin is a
single WebAssembly module that talks to the local Discord desktop client through
Cliamp's permission-gated `ipc:` byte stream and fetches optional artwork
through Cliamp's `http` service. There is no daemon, user service, or native
binary to install: install it with `cliamp plugins install` and keep using
Cliamp.

The plugin requires **Cliamp v3.1.0 or newer**, the first release with plugin
local IPC support. Older Cliamp builds reject the manifest's `ipc:` permissions;
for those hosts, stay on the historical 2.2 release line. Cliamp 2.x and
Cliamp's Lua plugin are not supported. Upgrading from 2.x or removing an old
`cliamp-rpcd` daemon? Follow the [migration guide](docs/migrating-to-3.0.md).

![Cliamp Discord Rich Presence](https://github.com/user-attachments/assets/f16ed6b7-052d-4bd3-b5a3-cdfc8fb64ff5)

> [!NOTE]
> The plugin runs wherever Cliamp exposes the local IPC and HTTP host services
> and Discord exposes its local socket or named pipe: Linux, Windows, and macOS.

This README covers using the plugin: install, run, configure, troubleshoot.
Building and internals live under [`docs/`](docs/) —
[Building from source](docs/building.md),
[Architecture](docs/architecture.md), and
[Releasing](docs/releasing.md) for maintainers.

---

## Contents

- [Prerequisites](#prerequisites)
- [Install](#install)
  - [Install the plugin](#install-the-plugin)
  - [Uninstall](#uninstall)
- [Start and verify](#start-and-verify)
- [Configuration](#configuration)
  - [Set it up from Cliamp](#set-it-up-from-cliamp)
  - [Add exact pages and images with Last.fm](#add-exact-pages-and-images-with-lastfm-optional)
  - [Use a custom Discord application](#use-a-custom-discord-application)
- [Use it](#use-it)
  - [Ask the plugin what it is doing](#ask-the-plugin-what-it-is-doing)
  - [Hide presence or open the diagnostics screen](#hide-presence-or-open-the-diagnostics-screen)
- [Update the plugin](#update-the-plugin)
- [Troubleshooting](#troubleshooting)
  - [Discord activity does not appear](#discord-activity-does-not-appear)
  - [Cliamp rejects the plugin manifest](#cliamp-rejects-the-plugin-manifest)
  - [The plugin does not log a successful publish](#the-plugin-does-not-log-a-successful-publish)
- [How it works](#how-it-works)

---

## Prerequisites

- Cliamp v3.1.0 or newer. It must accept `ipc:<pattern>` manifest permissions
  and expose the `ipc.connect`, `ipc.read`, `ipc.write`, and `ipc.close` host
  calls. The plugin also uses the `http` host service for optional artwork
  lookups. Older Cliamp builds reject the manifest; to build a suitable Cliamp
  from source, see [Building from source](docs/building.md).
- A matching entry in `[plugins] allowed_ipc` in `~/.config/cliamp/config.toml`,
  as shown under [Install the plugin](#install-the-plugin). Approval at install
  is the first check; the allowlist is the second.
- The Discord desktop client, signed in. Discord in a web browser does not
  expose the local IPC socket Rich Presence uses.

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
cliamp plugins install fazaimron27/cliamp-plugin-discord-rpc@v3.0.0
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
permission always carries the `ipc:` prefix, while `allowed_ipc` entries are
path patterns without that prefix. Cliamp reads the allowlist only at startup,
so fully quit and restart it after editing `config.toml`;
`cliamp plugins reload` does not reload the allowlist.

Approve to install, add the allowlist entry, then restart Cliamp so the running
player loads the module and allowlist.

### Uninstall

To remove the plugin, run:

```sh
cliamp plugins remove discord-rpc
```

The plugin stores one presence preference and one small identity-free
diagnostics record in Cliamp's plugin store. Remove that store entry too if you
want the hidden state and last publish report cleared.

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

There is no daemon process to keep open. If the plugin logs `local IPC
unavailable` or `ipc allowlist required`, check the local IPC permission and
allowlist, then follow the [troubleshooting section](#discord-activity-does-not-appear).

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

Remove any `transport` or `state_path` keys left from older releases; nothing
reads them in 3.0.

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
permission, which this plugin does not request. Keep `config.toml` readable
only by your user, as Cliamp already expects.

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
A key without Pro is not a broken setup: the plugin's diagnostics report
`Last.fm error 33: Pro Required - ...`, the logs carry the same failure, and
the card falls through to the keyless sources.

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

`from Cliamp` is the cover the playback state carries, `video thumbnail` is
derived from the video id, and `SoundCloud oEmbed` is the track's own cover read
from the provider's public document; none needs a key. `MusicBrainz` means the
player's own cover when Cliamp can publish it, a SoundCloud track's own cover
for SoundCloud, then Last.fm's image when a key resolves one, then an
album-level Cover Art Archive image; `Last.fm only` is a podcast episode, which
MusicBrainz does not catalog. In a link column, `catalog` is Last.fm's exact
page when a key resolves one, then MusicBrainz's exact page or its search, so
the artist stays linkable without a key; `provider search` is the service's own
search for the artist's name. A dash means that provider's path is published
nowhere at all: a local file has no public page, a podcast episode and a radio
stream have no stable identity, and the self-hosted servers resolve their
streams through URLs that carry a live credential. `Radio` covers Cliamp's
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

---

## Use it

### Ask the plugin what it is doing

Cliamp can run the plugin's own commands, which report what the plugin sees
before any of it reaches Discord:

```sh
cliamp plugins call discord-rpc status
cliamp plugins call discord-rpc check
```

`status` prints the release, the current player status, whether a state could
be published, the last successful publish, and the last error:

```text
plugin        3.0.0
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
  the card disappears at once; showing publishes the current track. The choice
  is stored in Cliamp's plugin store and survives a restart. If that store
  cannot be read, the plugin logs the failure once and keeps publishing, because
  a transient store error must not silence the card.
- `Alt+S` opens a diagnostics screen with the current track, the presence state,
  the publish result, and the last error.

The bindings need `keymap` and `ui`, and the card transport and optional
artwork add `http` and the `ipc:<pattern>` grants, so the trust prompt lists all
of them and highlights the local IPC patterns. A changed plugin file or
permission list needs fresh approval, because the player checks its bytes and
permissions against `plugins/.trust.json`; installing or updating asks for it,
and `cliamp plugins trust discord-rpc` re-approves an installed one.

---

## Update the plugin

The plugin has no process or service to keep running: its presence lives and
reconnects while Cliamp runs, and clearing activity happens before Cliamp
exits. Update it through Cliamp:

```sh
cliamp plugins update discord-rpc
```

If the new release changed the permission list, Cliamp shows the exact `ipc:`
patterns again and asks for fresh approval before loading it. Restart Cliamp or
run `cliamp plugins reload discord-rpc` when prompted. The `allowed_ipc`
allowlist is read only at startup, so restart Cliamp after editing it.

---

## Troubleshooting

Ask the plugin and read its log first:

```sh
cliamp plugins call discord-rpc check
cliamp plugins logs discord-rpc
```

### Discord activity does not appear

- Confirm the Discord desktop client is running under the same user session.
- Confirm the plugin is installed, approved, enabled, and loaded:
  `cliamp plugins list`, `cliamp plugins permissions discord-rpc`, and
  `cliamp plugins logs discord-rpc`.
- If using a custom application, confirm `app_id` exactly matches its Discord
  Application ID.
- Check that the player has granted the `ipc:` patterns and that
  `[plugins] allowed_ipc` in `~/.config/cliamp/config.toml` has an entry
  matching Discord's actual endpoint (for example
  `["$XDG_RUNTIME_DIR/discord-ipc-*"]` on Linux), then restart Cliamp. The
  approval output lists the exact manifest patterns. Also confirm Discord's
  socket or named pipe exists in one of the declared roots. `ipc allowlist
  required` in the log or `last error` means the allowlist is missing or does
  not match, and `cliamp plugins reload` does not reload it.
- A `connect to Discord` error in the log means Discord was absent or refused
  the connection; the plugin retries on its own with bounded backoff once
  Discord is available.
- If a custom `large_image` was configured, confirm that asset exists on your
  Discord application.

### Cliamp rejects the plugin manifest

A Cliamp build older than v3.1.0 rejects this manifest during install or scan
with an error naming the `ipc` permission (for example `unknown or duplicate
permission` or `ipc permission needs a pattern`). That build cannot run this
artifact: the manifest is validated before the guest starts. Upgrade Cliamp to
v3.1.0 or newer. If a machine must stay on an older Cliamp, use the historical
2.2 release line and its daemon-based install instead.

A newer Cliamp can still report `unknown host method "ipc.connect"` or
`ipc:<pattern> permission required` when the local IPC capability is missing or
the plugin's approval is stale. Re-approve with
`cliamp plugins trust discord-rpc` and restart Cliamp.

### The plugin does not log a successful publish

Check that `discord-rpc.wasm` is installed, approved, and enabled:

```sh
cliamp plugins list
cliamp plugins permissions discord-rpc
cliamp plugins logs discord-rpc
```

Approve a changed file with `cliamp plugins trust discord-rpc`, enable a
disabled one with `cliamp plugins enable discord-rpc`, then restart Cliamp and
play a track. `cliamp plugins call discord-rpc status` shows the last publish
time and the last error; `publishable no` explains a withheld state.

---

## How it works

The WebAssembly plugin runs the whole presence path inside Cliamp's sandbox. It
reads playback events, discovers Discord's local Unix socket or Windows named
pipe, opens a raw byte stream through Cliamp's permission-gated `ipc:` host
service, performs the Discord handshake and framing itself, and sends
`SET_ACTIVITY` updates for the current track. Optional Last.fm, SoundCloud, and
MusicBrainz artwork lookups go through Cliamp's `http` host service. Every piece
of work is incremental and driven by a single host timer, so no guest callback
blocks on Discord or a slow network request, and Cliamp closes the plugin's
connections when the plugin stops, reloads, or quits. Pausing or stopping clears
the activity, hiding clears it immediately, and Discord reconnects are handled
by the plugin's own backoff loop. There is no daemon, service, or second
process.

Live radio gets its current song from the station's stream metadata. When a
station row has no track title or artist, that metadata fills the empty line;
the card follows it as the station changes songs, and a livestream shows no
progress bar because there is no end to count down to.

The contract behind all of it — the state fields, package responsibilities, and
failure behavior — is in [Architecture](docs/architecture.md).
