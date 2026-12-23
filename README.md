# Cliamp Discord RPC Plugin

Discord Rich Presence for [Cliamp](https://www.cliamp.stream/). One sandboxed
WebAssembly plugin reads playback events, talks to the local Discord desktop
client through Cliamp's permission-gated `ipc:` byte stream, and fetches
optional artwork through Cliamp's `http` service. Install it with
`cliamp plugins install` and keep using Cliamp.

The plugin requires **Cliamp v3.1.0 or newer**; older Cliamp builds reject the
manifest's `ipc:` permissions. See the
[migration guide](docs/migrating-to-3.0.md) for 2.x hosts and old
`cliamp-rpcd` daemon cleanup.

![Cliamp Discord Rich Presence](https://github.com/user-attachments/assets/f16ed6b7-052d-4bd3-b5a3-cdfc8fb64ff5)

> [!NOTE]
> The plugin runs wherever Cliamp exposes the local IPC and HTTP host services
> and Discord exposes its local socket or named pipe: Linux, Windows, and macOS.

## Requirements

- **Cliamp v3.1.0 or newer** with plugin local IPC support (`ipc.connect`,
  `ipc.read`, `ipc.write`, `ipc.close`) and the `http` host service.
- The Discord desktop client, signed in. Discord in a web browser has no local
  IPC socket or named pipe.
- A matching `[plugins] allowed_ipc` entry in `~/.config/cliamp/config.toml`,
  added during [install](#install-the-plugin).
- Optional: a Last.fm API key whose owner has Last.fm Pro, for exact Last.fm
  pages and images.

No Discord Developer Portal registration is required for the default
community-maintained Cliamp Discord application; a custom application is
optional. See [Building from source](docs/building.md) if you need to build
Cliamp locally.

## Install

### Install the plugin

```sh
cliamp plugins install fazaimron27/cliamp-plugin-discord-rpc
```

Cliamp downloads `discord-rpc.wasm`, shows its SHA-256 and declared
permissions, and asks for approval. The plugin requests:

- `keymap` for the two key bindings and `ui` for the diagnostics screen;
- `http` for optional artwork lookups (Last.fm, SoundCloud, MusicBrainz/Cover
  Art Archive);
- `ipc:<pattern>` grants for the Discord endpoints it may open. The manifest
  lists the exact patterns for the runtime and temp roots (`$XDG_RUNTIME_DIR`,
  `$TMPDIR`, `$TMP`, `$TEMP`, `/tmp`), including Flatpak, Snap, and `discord`
  subdirectories, plus `discord-ipc-*` for the Windows named pipe.

Local IPC is a raw byte stream, so Cliamp prints a high-risk warning and shows
every exact `ipc:` pattern before approval. Approval is stored with the trust
record, and a changed artifact or new pattern needs fresh approval. Cliamp
still refuses its own `cliamp.sock`, `.pid`, and `.lock` files.

Cliamp's second local IPC check is the user allowlist. Add the matching path
pattern under `[plugins]` in `~/.config/cliamp/config.toml`, merging it with an
existing `[plugins]` section:

| Platform | `allowed_ipc` entry |
| --- | --- |
| Linux | `"$XDG_RUNTIME_DIR/discord-ipc-*"` |
| macOS | `"$TMPDIR/discord-ipc-*"` |
| Windows (TOML literal) | `'\\.\pipe\discord-ipc-*'` |
| Flatpak, Snap, or nested Discord layout | matching pattern from the approval prompt without `ipc:`, for example `"$XDG_RUNTIME_DIR/app/com.discordapp.Discord/discord-ipc-*"` |

Manifest permissions keep the `ipc:` prefix; `allowed_ipc` entries do not.
Cliamp reads `allowed_ipc` only at startup, so save the file, fully quit and
restart Cliamp, and then start or play a track. `cliamp plugins reload` reloads
the plugin but not the allowlist.

```toml
[plugins]
# Keep existing keys in this section.
allowed_ipc = ["$XDG_RUNTIME_DIR/discord-ipc-*"]
```

### Uninstall

```sh
cliamp plugins remove discord-rpc
```

The plugin keeps one presence preference and one identity-free diagnostics
record in Cliamp's plugin store. Remove that store entry as well if you want
the hidden state and last publish report cleared.

## Verify

1. Start the Discord desktop client and sign in.
2. Start or restart Cliamp and play a track.
3. Ask the plugin what it sees:

```sh
cliamp plugins call discord-rpc status
cliamp plugins call discord-rpc check
```

The first successful publish shows `Broadcasting to Discord: Artist - Track
(Album)` in Cliamp's status line for 20 seconds, or until another message
replaces it. The album appears only when the track has one. A playing track
should appear on your Discord profile; pausing or stopping clears it, and the
plugin reconnects when Discord restarts.

`status` prints the release, live player status, whether a state can be
published, the last successful publish, and the last error:

```text
plugin        3.2.0
status        playing
publishable   yes
last publish  2026-12-13T05:30:00Z
last error    none
```

`check` marks the same facts `ok` or `fail` and ends in a verdict:

```text
status        ok (playing)
snapshot      ok (publishable)
last publish  2026-12-13T05:30:00Z
last error    ok (none)
result        ok (ok)
```

The `snapshot` row is the compatibility label for the publishable line.
`publishable no` or `fail` names the reason, such as a player read failure or
no player state. The durable record holds no title, artist, album, or path.

## Configuration

Normal use needs no configuration. Optional settings live in Cliamp's
`~/.config/cliamp/config.toml` under `[plugins.discord-rpc]`:

| Key | Purpose |
| --- | --- |
| `app_id` | Discord application ID; blank uses the community Cliamp application. |
| `lastfm_api_key` | Optional Last.fm API key for exact Last.fm pages and images. |
| `large_image` | Discord application asset key; blank uses `cliamp`. |
| `large_text` | Hover text under the large image; blank uses the default. |
| `cta_label` | Optional label for a custom first button; set together with `cta_url` (1-32 characters). |
| `cta_url` | Optional HTTPS URL for that first button; set together with `cta_label` (up to 512 characters). |

```toml
[plugins.discord-rpc]
# lastfm_api_key = ""  # optional: exact Last.fm pages and images
# app_id = ""          # your own Discord application ID
# large_image = ""     # your own Discord application asset key
# large_text = ""      # hover text under that image
# cta_label = ""       # optional custom first button label
# cta_url = ""         # matching HTTPS URL
```

### Set it up from Cliamp

```sh
cliamp setup plugins.discord-rpc
```

The form edits the keys above and writes only `[plugins.discord-rpc]`;
`enabled`, comments, and unrelated sections stay as they are. Restart Cliamp
after saving so the plugin reads the new values. The Last.fm key is a regular
config value, not a secret-store field; keep `config.toml` readable only by
your user.

### Custom button (optional)

By default the card has one fixed button, `Run Cliamp in your terminal`,
linking to <https://www.cliamp.stream/>. Set both `cta_label` and `cta_url` to
add one static custom button ahead of it on every track. The label is 1-32
characters, the URL must be HTTPS with a host and no embedded credentials, and
the URL is capped at 512 characters. The values are not templates, so they stay
the same for every track. If only one field is set or validation fails, the
plugin logs a warning and omits the custom button, leaving the card with the
fixed app button. The title, artwork, and artist line still keep their own
track and artist links, and Discord allows at most two buttons in total.

### Last.fm (optional)

Create an API key from the
[Last.fm API account page](https://www.last.fm/api/account/create) and set
`lastfm_api_key`. Only the API key is needed; do not add the shared secret.

Last.fm requires the key's owner to have an active **Last.fm Pro**
subscription for `track.getInfo`, the method this plugin uses. Without Pro,
diagnostics and logs report `Last.fm error 33: Pro Required - ...`, and the
card falls through to the keyless sources instead of failing.

A Last.fm key adds exact Last.fm track and artist pages plus Last.fm images,
including artwork for podcast episodes, which MusicBrainz does not catalog.
Without a key, the card still uses a derived YouTube thumbnail, a publishable
player cover Cliamp carries on an allowlisted host, a SoundCloud track's own
cover from its public oEmbed page, and MusicBrainz/Cover Art Archive catalog
pages and album art for music tracks no provider page covers. See
[Behavior](docs/behavior.md) for artwork precedence, the provider table, host
allowlist, and cache rules, and [Third-party notices](THIRD_PARTY_NOTICES.md)
for the data terms of each service.

### Use a custom Discord application

Create an application in the
[Discord Developer Portal](https://discord.com/developers/applications), copy
its Application ID, and upload a square Rich Presence asset named `cliamp`.
Set `app_id` in `[plugins.discord-rpc]`. Newly uploaded Discord assets can take
several minutes to appear; if a custom `large_image` is missing, confirm the
asset exists on that application.

## Use it

### Key bindings

- `Alt+D` toggles Discord presence. Hiding clears the card immediately; showing
  publishes the current track. The choice is stored in Cliamp's plugin store
  and survives restarts. If the store cannot be read, the plugin logs the
  failure once and keeps publishing.
- `Alt+S` opens the diagnostics screen with presence state, player status,
  current track, publishability, last publish, and last error.

The manifest requests `keymap` and `ui` for these bindings. A changed plugin
file or permission list needs fresh approval: installing or updating asks for
it, and `cliamp plugins trust discord-rpc` re-approves an installed copy.

## Update

```sh
cliamp plugins update discord-rpc
```

If a release changes permissions, Cliamp shows the exact `ipc:` patterns again
and asks for fresh approval. Restart Cliamp or run
`cliamp plugins reload discord-rpc` when prompted. The `allowed_ipc` allowlist
is read only at startup, so restart Cliamp after editing it.

## Troubleshooting

Start with the plugin's own report and log:

```sh
cliamp plugins call discord-rpc check
cliamp plugins logs discord-rpc
```

| Symptom | Cause | Fix |
| --- | --- | --- |
| Cliamp rejects the manifest with `unknown or duplicate permission` or `ipc permission needs a pattern` | Cliamp is older than v3.1.0 and lacks plugin local IPC support | Upgrade Cliamp to v3.1.0 or newer; keep older hosts on the 2.2 release line via the [migration guide](docs/migrating-to-3.0.md) |
| `ipc allowlist required` in `last error` or the log | Missing or mismatched `[plugins] allowed_ipc` entry | Add the matching platform pattern above (without `ipc:`) and fully restart Cliamp; `plugins reload` does not reload it |
| `unknown host method "ipc.connect"` or `ipc:<pattern> permission required` | Running Cliamp lacks the local IPC host service, or approval is stale | Upgrade Cliamp, re-approve with `cliamp plugins trust discord-rpc`, then restart |
| `connect to Discord: ...` in the log | Discord is absent, signed out, or using another session or endpoint | Start and sign in to the Discord desktop client; confirm its socket or named pipe exists. The plugin retries with bounded backoff |
| Discord shows nothing while `check` reports `result ok` | Presence is hidden, or Discord started after Cliamp | Press `Alt+D` to show presence, or wait for the plugin to reconnect; `Alt+S` shows the diagnostics screen |
| The plugin never logs a publish | Plugin is disabled, missing, or not approved | Check `cliamp plugins list`, `cliamp plugins permissions discord-rpc`, and `cliamp plugins logs discord-rpc`; approve with `cliamp plugins trust discord-rpc` or enable it, restart Cliamp, and play a track |

If a custom application is configured and its image or card is wrong, confirm
`app_id` exactly matches the Application ID and `large_image` names an asset on
that application.

## How it works

The WebAssembly plugin runs inside Cliamp's sandbox. It builds playback state
from Cliamp events, resolves optional artwork through `http.request`, and owns
Discord's handshake, framing, `SET_ACTIVITY`, ping replies, clears, and
reconnect backoff over `ipc.connect`. Each callback does at most one host
operation and schedules the next with Cliamp's timer. Pausing, stopping,
hiding, and quitting clear the card; live radio uses stream metadata when
present and `Live Radio` otherwise, skips catalog artwork for station-only
streams, and shows no progress timeline.

The host IPC contract, package map, and testing rules are in
[Architecture](docs/architecture.md). Playback, artwork, catalog, link,
failure, and diagnostics rules are in [Behavior](docs/behavior.md).

## Documentation

See the [documentation index](docs/README.md), or jump directly to:

- [Behavior](docs/behavior.md) — playback, artwork, links, failures, diagnostics.
- [Architecture](docs/architecture.md) — runtime, host contract, packages, tests.
- [Building from source](docs/building.md) — local build and test workflow.
- [Releasing](docs/releasing.md) — version contract and release checklist.
- [Comment convention](docs/comments.md) — Go comment rules for reviewers.
- [Migrating to 3.0](docs/migrating-to-3.0.md) — upgrade from 2.x; daemon cleanup.
- [Third-party notices](THIRD_PARTY_NOTICES.md) — external services and terms.
- [MIT License](LICENSE) — project license.

## License

MIT License. See [LICENSE](LICENSE).
