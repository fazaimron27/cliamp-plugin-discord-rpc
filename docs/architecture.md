# Architecture

Cliamp Discord RPC ships as one sandboxed WebAssembly plugin. On a Cliamp build
that exposes its permission-gated local IPC byte stream, the plugin owns the
whole Rich Presence path inside Cliamp: it reads playback events, resolves
optional artwork through Cliamp's `http` service, speaks Discord's handshake and
framing over a raw local socket or named pipe, and updates the card while
Cliamp runs. There is no daemon or native binary on that path.

The plugin keeps a fallback for hosts that accept the manifest but lack or
refuse the local IPC capability at runtime. On that path it publishes retained
playback snapshots to Cliamp's IPC broker for the `cliamp-rpcd` daemon, which
owns Discord IPC and the optional catalogs. Cliamp builds that predate the
`ipc:` manifest permission reject this artifact before loading it and use the
2.2 release line and its daemon-based plugin instead.

## Data Flow

```text
Preferred: Cliamp with local IPC support + discord-rpc.wasm
  playback events -> guest engine (one incremental step per callback)
    -> host http.request
         -> Last.fm track.getInfo (optional)
         -> SoundCloud oEmbed (SoundCloud paths only)
         -> MusicBrainz recording search
            -> Cover Art Archive front-500
    -> host ipc.connect/read/write/close -> Discord SET_ACTIVITY
    -> host timer.after -> next step

Fallback: Cliamp accepting manifest without local IPC capability
  -> publish("playback", snapshot, retain = true)
       -> Cliamp in-memory event broker
       -> ~/.config/cliamp/cliamp.sock subscription
  -> cliamp-rpcd
       -> artwork catalog requests
       -> Discord SET_ACTIVITY
```

The root-level `discord-rpc.wasm` is the single artifact Cliamp installs from
this repository. Its embedded manifest declares `keymap`, `ui`, `http`, and the
exact `ipc:<pattern>` grants for the Discord endpoints the plugin may reach,
including the runtime and temp roots, Flatpak/Snap subdirectories, and the
Windows named-pipe pattern. Cliamp validates those permissions before loading
the guest and checks them again at each IPC call. A connection also needs a
matching entry in `[plugins] allowed_ipc` in `config.toml`, which Cliamp reads
at startup. Allowlist entries use the same path syntax and may omit the `ipc:`
manifest prefix, so the Linux example
`allowed_ipc = ["$XDG_RUNTIME_DIR/discord-ipc-*"]` pairs with the manifest's
`ipc:discord-ipc-*` grant. Both checks must match the resolved endpoint.

## Local IPC Host Contract

Cliamp provides four permission-gated byte-stream calls: `ipc.connect` resolves
a requested endpoint against the manifest's `ipc:<pattern>` grants, opens the
Unix socket or Windows named pipe, and returns a connection ID plus Cliamp's
PID; `ipc.read` and `ipc.write` transfer base64 chunks with bounded timeout and
size limits; `ipc.close` releases one connection. Patterns are restricted to
user runtime/temp roots and Windows named pipes, allow a wildcard only in the
final segment, reject escapes, TCP paths, and Cliamp's own `cliamp.sock`,
`.pid`, and `.lock` files, and are re-checked after resolving symlinks. A
plugin can hold at most eight IPC connections, and each read or write is capped
at 1 MiB. Cliamp closes the plugin's IPC connections when the plugin stops,
reloads, or closes.

The host carries only raw bytes. The plugin implements Discord's handshake,
frame codec, request correlation, ping/pong replies, activity clearing,
candidate endpoint discovery, and reconnect logic. It discovers whether the
host exposes the capability by probing `ipc.close` with the always-unknown ID
zero: an unknown-method or permission refusal selects the retained-snapshot
fallback, never a Cliamp version string.

## Pub/Sub Contract

The plugin publishes the exact topic `plugin.discord-rpc.playback`. Cliamp
constructs that namespace from the plugin's registered ID, so one plugin cannot
impersonate another. Each payload is a complete playback snapshot:

- `status`: `playing`, `paused`, or `stopped`
- `title`, `artist`, and `album`
- `year`
- `duration` and `position` in whole seconds
- `stream`
- `stream_title`, a stream's live metadata such as the current song on a radio
  station; optional
- `live`, whether the track has no boundary so a progress bar would be a lie;
  optional
- `path`, used only as private local track identity
- `album_art_url`, the cover Cliamp holds for the track when it has a public
  one; optional, and published only when its host is allowlisted
- `plugin_version`, the release that published the snapshot, used only to report
  a mismatched plugin/daemon pairing

The daemon logs a warning once per distinct `plugin_version` whose release line
differs from its own, then keeps running. The warning names the half to replace
and prints the command that does it, because the two halves are installed
independently: the plugin from Cliamp's plugin installer, the daemon from a
release archive or a source build, so either one can be the stale side. A patch
difference is silent: it cannot change this payload, so there is nothing for the
user to act on. A different major line is not a half to update but a pairing
that cannot work, so `--check` fails on it where a minor skew only warns. A
plugin old enough to omit the field predates the report and is not warned
about. The sentence it prints comes from `version.Explain`, which the `--check`
diagnostic prints too, so the two describe one pairing one way; only the running
daemon appends the remedy, because only it knows it is running. The daemon's own
release identity lives in `daemon/internal/version`, which the `--version` flag,
the startup log, and the `User-Agent` Last.fm and MusicBrainz read all use.

The daemon speaks IPC protocol 3 only. A server that answers with a structured
`invalid_version` error is a player this release cannot pair with, so the
daemon reports the line to install rather than retrying in an older protocol:
2.0 removed the protocol 2 fallback along with the Lua plugin it existed for.
Every other failure is reported as it arrived. Protocol 3 sends the topics
under `params` and names the method `events.subscribe`, so the daemon sends
`{"version":3,"id":...,"method":"events.subscribe","params":{"topics":[...]}}`.
Replies are validated against the version, the reply ID, and the error object.

The event is retained in Cliamp memory. A daemon that starts after playback has
begun receives the newest snapshot immediately. Retention is process-local and
is never written to disk.

Cliamp assigns a process-local event sequence and timestamp, published as
`time_ms` in **Unix milliseconds**. The daemon converts it to the seconds its
timeline uses. The unit matters because the daemon derives Discord's timeline from the
event timestamp and the playback position: a millisecond count read as seconds
would put the observation some 56,000 years ahead of the clock and re-anchor the
progress bar on every snapshot, which is indistinguishable from the
re-anchoring a real track change causes. Snapshots whose positions match
natural progression preserve the timeline; a track change, resume, or position
jump creates a new anchor.

## WebAssembly Plugin

`plugin/` is a Go WASI reactor built with Cliamp's ABI 1 SDK. It subscribes to
five events — `app.start`, `track.change`, `playback.state`, `player.seek`,
and `app.quit` — and handles the host timer callback that drives the daemonless
engine. The fallback snapshot builder still produces the document `cliamp-rpcd`
accepts: a field an event carries wins, a field it omits is read from
`player.get` or `track.get` once per snapshot, and a snapshot without a status is
withheld and logged.

The manifest requests `keymap` for the two key bindings, `ui` for the
diagnostics screen, `http` for artwork lookups, and the exact `ipc:<pattern>`
grants for Discord discovery. Every other call the plugin makes — `config`,
`log`, `ui.message`, `publish`, `time`, `store.*`, `player.get`, `track.get`,
`http.request`, `timer.*`, and the `ipc.*` byte-stream calls — is either
implicit host access or gated by one of those declared permissions. The exact
IPC patterns come from the Discord endpoint list in `plugin/internal/discord`,
so the manifest cannot grant less or more than the client can reach. `Alt+D`
flips a stored flag: hiding clears the activity and suppresses connection while
hidden, while showing publishes a fresh state or lets the engine reconnect. A
flag that cannot be read is logged once and does not suppress publishing, so a
broken store cannot silently disable the card. `Alt+S` opens a `ui.screen` table
built from one live reading plus the stored record. Because Cliamp checks a
file's bytes and permissions together, an upgraded plugin needs fresh approval
when either changes, and the approval screen highlights every `ipc:` pattern as
high-risk local IPC access. The separate `allowed_ipc` allowlist in
`config.toml` must also match the endpoint, and Cliamp reads it at startup.

The daemonless engine in `plugin/internal/engine` is incremental rather than
blocking: each event or timer callback performs one bounded host IPC operation,
one HTTP fetch, or one state transition, then schedules a single `timer.after`
for the next step. The artwork resolver exposes both the existing blocking
merge and the guest's one-request-at-a-time `Lookup`, which paces MusicBrainz
without sleeping inside the guest. The Discord client buffers partial reads,
correlates replies by nonce, answers pings, tries candidate endpoints in small
batches, and keeps its backoff state across callbacks. Shutdown sends a bounded
activity clear before closing the connection. If a host call reports an
unknown method or missing permission, the engine switches to the fallback once,
closes its own handles, and publishes the snapshot for `cliamp-rpcd`.

Two commands, `status` and `check`, report from inside Cliamp. They share one
host reading and print the release, the current status, whether a snapshot is
publishable, the last successful publish, and the last error; `check` marks each
line and ends in a verdict. Every publish attempt folds into one record under
the `diagnostics` store key. The record is identity-free by construction — no
title, artist, album, or path — and is written when the verdict changes or once
a minute, because `playback.state` arrives every second and the host replaces
the store file atomically on each write. A store write failure is logged and
never replaces the publish result.

## Repository Layout

```text
cliamp-plugin-discord-rpc/
├── daemon/                  # cliamp-rpcd fallback
│   ├── cmd/cliamp-rpcd/
│   └── internal/
│       ├── artwork/
│       ├── cliamp/
│       ├── config/
│       ├── daemon/
│       ├── diag/
│       ├── discord/
│       ├── playback/
│       ├── presence/
│       ├── release/
│       ├── style/
│       ├── tracklink/
│       └── version/
├── docs/
├── plugin/
│   ├── go.mod
│   ├── main_wasip1.go
│   ├── daemonless_wasip1.go
│   ├── host_wasip1.go
│   ├── plugin.json
│   ├── setup.json
│   ├── snapshot.go
│   ├── snapshot_test.go
│   ├── internal/
│   │   ├── artwork/
│   │   ├── discord/
│   │   ├── engine/
│   │   ├── playback/
│   │   ├── presence/
│   │   └── tracklink/
│   └── sdk/
├── discord-rpc.wasm
├── install.sh
├── uninstall.sh
├── test/
│   └── install_test.sh
├── cliamp-rpcd.service
└── go.mod
```

## Go Packages

The guest module under `plugin/` implements the daemonless path:

- `plugin/internal/engine` is the incremental state machine: timeline anchors,
  activity keying, artwork stepping, Discord lifecycle, backoff, hidden/idle
  handling, bounded shutdown, and fallback latching.
- `plugin/internal/discord` owns endpoint candidates and their matching
  `ipc:` patterns, frame encoding/decoding, handshake, request correlation,
  ping/pong, read buffering, and reconnect candidate selection.
- `plugin/internal/artwork` is the artwork precedence and catalog merge
  (Last.fm, SoundCloud oEmbed, MusicBrainz/Cover Art Archive), with an
  incremental `Lookup` for the guest and a `Fetcher` seam over Cliamp's
  `http.request` host call.
- `plugin/internal/playback`, `plugin/internal/presence`, and
  `plugin/internal/tracklink` are shared snapshot, Discord activity, and
  path-to-public-link rules with no host dependency.
- `plugin/host_wasip1.go` adapts Cliamp host services (`ipc.*`, `http.request`,
  `config`, `log`, and timers) to the engine, while
  `plugin/daemonless_wasip1.go` chooses the mode and forwards fallback snapshots.

The fallback daemon remains in the repository for hosts that cannot use local IPC:

- `daemon/cmd/cliamp-rpcd` handles startup and operating-system signals.
- `daemon/internal/diag` is the logging seam. Each component's lines reach it
  tagged with the name of the component that wrote them, and the writer `main`
  chose is the only place that decides how those lines are shaped or where they
  go. That is what lets a test hold a component's output without swapping the
  process-wide log writer and racing every other test in the binary.
- `daemon/internal/config` loads flags, environment overrides, and
  `[plugins.discord-rpc]` from Cliamp's TOML config. The removed `transport` and
  `state_path` keys are still read, but only so the daemon can say they are
  ignored; no flag or environment variable selects a transport.
- `daemon/internal/version` holds the daemon's release identity: the version
  constant the plugin manifest, the release tag and the bundled installer all
  restate, the user agent every request from this program carries, and the two
  orderings over a release line — the handshake's, which ignores the patch because
  a patch cannot change the pub/sub payload, and the release check's, which does
  not, because a patch release is still something to install. The release-identity
  section above describes that pairing and which half each reader reports on.
- `daemon/internal/cliamp` subscribes to retained and live plugin events over
  Cliamp's owner-only Unix socket. It also issues a `state.get` request over a
  short-lived connection of its own when a snapshot carries no cover, for plugins
  that predate `album_art_url`.
- `daemon/internal/playback` validates snapshots and derives private identity
  and public presence keys.
- `daemon/internal/presence` builds typed Discord Listening activities.
- `daemon/internal/release` is the project's release identity and everything read
  from it: the repository and the raw host, the newest-release lookup, the feed of
  released tags, and a release's own published installer. It holds no policy about
  the answer, because what to do about being behind depends on which half is
  asking, and only the daemon knows that.
- `daemon/internal/artwork` merges a track's artwork from the playback path, the
  cover the player carries, Last.fm, and MusicBrainz with the Cover Art
  Archive, reporting the merge in stages and caching both catalogs.
- `daemon/internal/tracklink` maps a playback path to the public page it belongs
  to. It holds no network and no dependency beyond the standard library, because
  every value it is handed comes from a provider or a player: it is a refusal
  machine first, and a path it does not recognise is published nowhere.
- `daemon/internal/discord` implements socket discovery, framing, handshake,
  and `SET_ACTIVITY` over Discord IPC.
- `daemon/internal/daemon` coordinates subscriptions, artwork, timelines,
  reconnects, refreshes, activity clearing, and the check for a newer release,
  which runs beside the loop rather than in it so a slow GitHub cannot delay a
  presence update. It also owns the `--check` diagnostic, which probes the
  subscription in isolation and reports it without starting the run loop, and the
  `--upgrade`, `--update`, and `--preflight` commands. `--upgrade` installs the
  daemon by running the target release's own installer and restarts the unit;
  `--update` installs the plugin through the Cliamp that owns the socket rather
  than through `PATH`, asks that player to reload the new module when it supports
  one, and refuses a release on another line. `--upgrade --update` installs both,
  daemon first. `--preflight` resolves the player the same way and exits 0 when
  it can load this release, or when none is installed, so the installer can gate
  on it.
- `daemon/internal/style` holds this repository's comment convention, the one
  written for contributors in `docs/comments.md`. It has no API on purpose: a
  convention belongs to no single package, so this one exists to give the guard
  beside it a home and to state the rule where a Go reader meets it.

## Playback Behavior

Playing tracks publish a Listening activity with title, artist, artwork, and a
client-rendered progress timeline. Paused and stopped playback clear the card.
Discord cannot freeze an activity timer, so clearing on pause is the reliable
Spotify-like behavior. Resuming publishes a new timeline anchored to the saved
position.

A stream can carry only its live metadata: a station row with no track title,
or a title with no artist. `stream_title` fills the empty line, details first
and then the artist slot, but never both with the same text, so a station that
sends one string still gets one line. A livestream `live` snapshot gets no
timeline even when the engine reports a duration for its buffered window,
because there is no end to count down to; a zero duration is omitted either
way. The stream title changes without a track change, so it and the live flag
are part of the presence key and republish the card when the station's metadata
moves.

On the daemonless path, the guest engine clears on pause, stop, hidden, and a
bounded shutdown send, and reconnects to Discord with its own bounded backoff
while Cliamp runs. On the fallback path, a subscription disconnect clears
activity immediately: this handles clean and unclean Cliamp exits without
heartbeat expiry. The daemon reconnects with bounded backoff and receives
retained state when Cliamp is available again.

## Artwork

The image is chosen by precedence, and the requests that feed it are made in
cost order. Precedence is the derived thumbnail, then the player's own cover,
then a SoundCloud track's own oEmbed cover, then Last.fm's image, then an
album-level Cover Art Archive image. The cheapest source is derived from the
playback path: a YouTube video's id names a thumbnail on a host that publishes
one, so the image arrives with no request at all. Next is the cover the player
holds: the snapshot's `album_art_url` costs nothing beyond the snapshot the
plugin already has. The guest engine uses only that snapshot cover; the fallback
daemon additionally asks `state.get` over a separate socket when a snapshot
omits the field.
A SoundCloud track then gets its own cover from the page's public oEmbed
document, which is exact and needs no key; it is asked after the player so a
snapshot cover costs nothing, and before MusicBrainz because the provider's art
is the track's own. The catalogs come last, because each costs a request:
Last.fm's `track.getInfo` when a key is configured, then MusicBrainz's Cover Art
Archive `front-500` as the residue.

The player's image outranks both catalogs because it is the track's own cover
and costs no request. SoundCloud's cover outranks them for the same reason,
which is what keeps a SoundCloud card independent of MusicBrainz being
reachable. Last.fm outranks MusicBrainz because it is usually the exact cover
rather than the album's. The guest reads the snapshot cover without a socket
call. The daemon's extra `state.get` fallback is consulted after Last.fm because
a socket nobody is listening on costs its whole timeout, and charging that to
every track would delay the cards that do not need the player; a snapshot that
already carries the cover pays nothing either way. SoundCloud is consulted after
the player because the document costs a request and only a SoundCloud path can
answer it.

The two cheaper sources are gated by their own rules rather than trusted. The
snapshot cover is already the answer for the track it arrived with, so it needs
no path match; the `state.get` answer is used only when the path it describes is
the track being reported, because the player answers from live state and an
answer can describe a track it has already left. Both are accepted only when the
URL's host is on the allowlist: `i.scdn.co` for Spotify,
`thumbnailer.mixcloud.com` for Mixcloud, `resources.tidal.com` for Tidal,
`avatars.yandex.net` for Yandex Music, `static.qobuz.com` for Qobuz, the
`p1`-`p4.music.126.net` shards for NetEase, and the four `i1`-`i4.sndcdn.com`
artwork shards. It is an allowlist rather than a blocklist because a blocklist
fails open the moment a provider is added. The consequence is deliberate:
podcast artwork, whose host is whatever the publisher's feed points at, and
local artwork, which is a `file://` URL, are refused and those tracks fall back
to the catalogs. Anything added to the list is a host whose URLs are public by
construction.

The SoundCloud rows are not snapshot rows. Cliamp publishes no SoundCloud
cover, so the source reads the provider's own oEmbed answer and accepts only a
thumbnail on one of those shards; an answer naming any other host is a miss,
and a shard SoundCloud adds later is a row to verify rather than a suffix that
fails open.

The list is short because most providers still do not carry a remote cover.
Spotify, Mixcloud, Tidal, Yandex Music, Qobuz, and NetEase publish one;
SoundCloud is the exception in the other direction, because the plugin asks its
own public document. The rest either omit the cover or expose it solely through
a method Cliamp calls for its own UI, and embedded art is a `file://` cache path
Discord cannot render. Widening the allowlist for a snapshot cover is therefore
a provider change first; guessing a CDN host from a provider's public page would
put an unverified destination on the card, and MusicBrainz's album-level cover
remains the tier for those tracks until a provider emits a real URL. A provider
with its own public document, as SoundCloud has, is the other verified route.

A non-empty snapshot cover that fails those rules is a miss, not a reason to ask
the daemon's `state.get` fallback: the player answers from the same state and
would report the same value, so the second request would only cost its timeout.

The track's own page and its artist's page come from a catalog, and the
provider's page outranks both. Last.fm supplies them when a key resolves the
track and is asked first. MusicBrainz supplies the recording and artist pages
when the path identifies no provider page and the pages are still missing. The
merge is per field rather than per source for exactly that reason: a source that
won the image and answered with its own result whole would drop the pages, which
would cost Spotify and Mixcloud their exact track and artist links the moment
they gained artwork.

A request that already has those two things — the provider's track page, the
provider's artist route, and an image — skips both catalogs altogether. Nothing
either lookup could return would render: the provider links outrank both catalog
pages and the image is already known. The decision is a pure parse of the path
and a check of the snapshot cover, so it costs no request; it is the reason a
Pro-gated or rate-limited provider is not contacted once per Spotify track. The
resolver still verifies the image, so a caller that marks a request covered
without a publishable cover falls back to the normal merge rather than publishing
nothing.

Last.fm's response carries the two pages alongside the image, so reading them
costs no request the artwork did not already make. What a lookup found is
remembered with an expiry: an entry naming an image is reused for an hour, while
an answer carrying no image is retried after 30 seconds. A track's artwork does
not change while it plays, but whether Last.fm could supply it can, so a
transient miss outlives nothing and the resolver does not accumulate a lookup
for every track the daemon has ever seen.

MusicBrainz asks for a little more care. The service allows one request per
second per IP, so its requests are serialized and paced rather than merely
issued, and a 503 is retried once after the interval. A search result is cached
for an hour, a miss for 30 seconds, and cover answers on the same split. A
search and its cover check share one rate limiter, so a track that needs both
still costs two paced requests, never two in parallel. A release group with no
front image is the archive's 404 and not a failure; a 5xx is a failure and is
reported.

SoundCloud's document is read once per track and remembered on the same split:
a URL for an hour, an answer without one for 30 seconds. A 404 means the track
is private or gone, not that the service failed; a 5xx is a failure and is
reported as `SoundCloud returned HTTP ...` beside the merged answer. Only a
SoundCloud track page is asked, so the source costs nothing on every other
provider. When every source misses, the image falls back to the Discord
application asset configured by `--large-image`.

In the daemon the lookups run on their own goroutine, and the loop publishes a
Listening activity as soon as it knows the track — with artwork when the answer
is already in hand, and again whenever a lookup reports a new one. In the guest
engine there are no goroutines: `artwork.Lookup` performs at most one HTTP fetch
per timer callback, returns a pace wait for MusicBrainz instead of sleeping, and
reports the merged answer incrementally. Each callback is bounded so a slow
catalog cannot hold up a pause, stop, or track change past Cliamp's hook
timeout.

A lookup therefore reports in stages rather than once at the end, because its
sources do not cost the same. A playback path the derived source can read is
reported before either catalog is asked, so the card carries the thumbnail
without waiting on a request that, on those paths, changes nothing the card
renders: the provider link outranks both catalog pages. Every report is a
complete merged answer rather than one source's contribution, so the per-field
precedence holds between them and no report can shadow the pages. A path the
derived source cannot read is reported exactly once, at the end — the snapshot
cover, when there is one, is merged into that report. The guest performs the
same stages with at most one HTTP request per callback; the daemon also consults
its `state.get` fallback after Last.fm and before SoundCloud and MusicBrainz so
that a socket nobody is listening on charges its timeout to the tracks that need
Last.fm anyway rather than to every track.

The community-maintained default Discord application ID is used unless a custom
ID is supplied through `plugins.discord-rpc.app_id` (or, on the fallback daemon,
`--app-id` or `CLIAMP_DISCORD_APP_ID`).

Last.fm is consulted only when a `lastfm_api_key` is supplied, and the resolver
skips it when the key is absent, so a keyless plugin makes no Last.fm lookup at
all. The other sources need no key, so a keyless card still gains the derived
thumbnail, the snapshot cover, and — for a music track no provider page covers —
MusicBrainz's recording and artist pages and an album-level cover. What it loses
is Last.fm's exact track and artist pages, its image, and any artwork for a
podcast episode. The catalog pages are never constructed from the artist and
title: Last.fm's own slug rules fold case and rewrite punctuation, so a built URL
is correct for most tracks and quietly wrong for the rest, which is the failure
`internal/tracklink` exists to refuse. MusicBrainz pages come from identifiers
the search returned, not from a constructed slug. When no exact page exists, the
card falls back to a MusicBrainz search, which needs no key.

A refusal from Last.fm is reported with Last.fm's own code and message —
`Last.fm error 33: Pro Required - ...` — whether it arrives in a 200 error
object or in a non-200 body. Both are read because the status line alone cannot
tell a refused key from a track with no artwork, and the code is what names
which it was. The failure costs Last.fm's contribution, not the card: the
resolver falls through to MusicBrainz and reports the failure beside the answer
the catalog supplied.

## Card Links

The title, the artist, and the album art are links when the plugin knows where
they should point, and the first button is labelled for its destination: the
name so the card never promises one catalog and then opens another, with a
single "Open in" verb in front of it. The verb stays the same whether the page
plays the track, only describes it, or is a search for it, because the button
opens a page in every case and "Open" claims no playback the destination cannot
deliver. None of this costs a request: each URL is either already in the payload
or a string parse of it.

The track link is the provider's own page when the playback path identifies one,
otherwise the catalog's exact page when a lookup resolved one, otherwise nothing
— the title is not linked to a search page. The title and the artwork share this
link, so the artwork is clickable whether the image above it is the track's own
art or the fallback asset: keying that on "is there album art" would leave the
artwork inert for everyone without a key, and on every track the catalogs have no
image for.

The artwork's *image* has a precedence of its own, which is not this ladder and
is not the same lookup any more — see § Artwork.

The button falls back one step further, to a MusicBrainz search, and is dropped
only when there is no artist and title to search for. It is not withheld from a
stream: whatever is playing has a name, the search works from a name alone, and
withholding it made the same stream show a different card depending on whether a
key happened to be configured.

`internal/tracklink` owns the path-to-URL mapping, and all three of its
mechanisms are allowlists. A `spotify:track:`, `tidal://track/` or
`qobuz://track/` URI is translated into a public page after its id is
charset-checked — the opaque form is the provider's own, so the page has to be
constructed. A YouTube watch URL
and a NetEase page URL are checked against a host allowlist and then **rebuilt
from the id**, so `list=`, `index=` and `t=` cannot ride along, a `#/song`
fragment cannot survive, and the host that is published is one this daemon
constructed. A SoundCloud or Mixcloud page has no id to rebuild from, because
the path slug *is* the identity; those two are the one case that republishes a
path the provider chose, after a host allowlist, an exact segment count and a
reserved-word check, and with the query and fragment dropped. Each mechanism
guarantees less than the one before it. A path matching none of them is
published nowhere, which is what keeps a local filename and the
credential-bearing stream URLs of the five self-hosted providers off the card.

The artist follows a different precedence, because no artist id exists anywhere
in the pipeline: providers do not hand one to a plugin, and `ProviderMeta` never
crosses that boundary. So the artist links to the provider's own artist search
for that name when the path identified one **and that provider has a confirmed
search route** — five of the nine do not, and for those the artist falls
through to the tiers below — otherwise to the exact artist page when a catalog
supplies one, otherwise to MusicBrainz's search — which makes the artist
linkable in more cases than the track is, since the last two tiers need neither
a key nor an id.

The provider search outranks the exact page deliberately. A provider link means
the listener is playing from that service, and the artist should not point
somewhere other than the title and the button beside it. Ordering these the
other way round would leave the provider tier unreachable for anyone with a
Last.fm key, since a successful lookup returns an artist page almost every time.

## Failure Handling

On the daemonless path, Discord connection failures are retried with bounded
backoff while playback is active, failed activity updates close the current
connection so the next attempt starts clean, and a rejected activity is latched
so the same card is not resent every tick. Host IPC failures invalidate the
connection; a timeout returns empty data with `eof: false` and does not kill a
healthy stream by itself. If a host call reveals that the local IPC capability
is missing or unapproved, the engine latches unsupported, closes its handles,
and publishes the snapshot for the daemon fallback. On `app.quit`, the engine
tries a bounded clear before closing, so an unanswered clear cannot hang
shutdown. Hidden mode clears any shown card and suppresses new connections until
shown again. A timer scheduling failure is logged once because no further steps
can be driven.

On the fallback path, Discord connection failures leave the daemon running.
Presence refresh retries reconnect even when playback state does not change.
Failed activity updates close the current Discord connection so the next attempt
starts cleanly. Cliamp subscription failures also leave the daemon running: it
reconnects with bounded backoff, clears stale Discord activity when the stream
closes, and gets the retained snapshot after reconnecting. On SIGINT or SIGTERM,
the daemon clears activity before closing Discord IPC.

A frame the daemon or guest cannot decode, and a snapshot the daemon rejects as
invalid, are each logged and dropped. A rejected snapshot is never republished,
so Discord keeps showing the last good activity, and the log line is the only
account of why presence stopped moving. Each discard names its own reason,
because the two have different causes: an undecodable frame means the connection
is broken, while a rejected snapshot means a complete frame carried values the
daemon will not accept.

## Testing

Every test lives beside the package it tests, in that package's directory. There
is no separate test tree, so the directory a test is found in is the package it
covers. Which of the two test packages it is written as says what it is allowed
to see, and that choice is the whole rule:

- the **external test package** (`playback_test`) can reach only the exported
  surface, so a rename or a removed symbol inside the package cannot silently
  keep it passing — this is where a contract test belongs;
- the **package itself** (`playback`) is for a test whose subject has no public
  surface at all, such as a value the API deliberately does not report.

The plugin is half the shipped surface. It is a nested Go module, so the
daemon's `./...` does not reach it. `plugin/snapshot_test.go` holds the key set
the daemon accepts, the event-versus-player precedence, the withhold rules
against `buildSnapshot`, and the manifest permission list generated from the
Discord endpoint table. The guest's own packages test the incremental artwork
step, Discord codec/client lifecycle, playback/presence rules, and engine state
machine with injected clocks, timers, and HTTP/IPC hosts. A daemon test reads the
committed `discord-rpc.wasm` and its embedded `cliamp` custom section, so the
artifact cannot drift from `plugin.json` without failing the suite. The guest
itself is compiled by CI with `GOOS=wasip1`, which catches an ABI or SDK import
break without installing Cliamp. Against a Cliamp build that carries the local
IPC permission, the plugin can be exercised end-to-end with a mock Discord
socket; the fork's plugin host tests cover the raw IPC service itself.

The WebAssembly module is tested in its own step: `cd plugin && go test ./...`.
