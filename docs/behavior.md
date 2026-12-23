# Behavior

This document is the reference for what the plugin does at runtime: how
playback state becomes a Discord card, how artwork and links are chosen, how
provider data is cached, and how failures and diagnostics are reported.
[Architecture](architecture.md) describes how the code is arranged; the
[README](../README.md) covers install and use.

## Playback and timeline

The plugin subscribes to `app.start`, `track.change`, `playback.state`,
`player.seek`, and `app.quit`, plus the host timer that advances its
incremental work. A playback event is assembled into one complete state: a
field the event carries wins, and a field it omits is read once from
`player.get` or `track.get` for that event. A state without a status is
withheld and logged as `no player state available, skipping publish`; an event
document that cannot be decoded or a live read that fails is logged and
recorded as a failed publish. The previous Discord activity stays on the card
until a new state succeeds or playback clears.

While a track is playing, the plugin publishes a Listening activity:

- the title is the details line, falling back to live stream metadata;
- the artist is the state line, falling back to live stream metadata when it
  does not duplicate the details line; a station-only live stream with neither
  an artist nor stream metadata uses `Live Radio` as its state, while its
  member-list status displays the station title from details;
- the album is the large-image hover text unless it is empty or repeats the
  title, in which case the live stream title fills it when one exists; a
  station-only live stream omits the fallback hover text so Discord does not
  print `Live Radio` twice;
- text is bounded for Discord: details to 48 runes, state to 40 runes, hover
  text to 128 bytes, and any field under two runes is omitted;
- the progress timeline is sent only while playing when the track has a
  duration and is not live.

Timeline anchors come from the observation time and playback position.
Playback of the same track that stays within two seconds of expected progress
keeps the existing start time; a track change, resume, seek, or position jump
re-anchors it at `observed - min(position, duration)`. A livestream shows no
progress timeline even if the player reports a buffered duration, because
there is no end to count down to.

A stream's live metadata fills whichever visible line is empty: the details
line when the track names no title, then the artist line when the track names
no artist. The same text is never repeated on both lines. Because the stream
title changes without a track change, it is part of the republish key, along
with the live flag.

Stream titles are resolved the way Cliamp displays them: `Artist - Title`
replaces both lines, a title without ` - ` replaces the title, and a title
containing the separator with a blank part keeps the track values. This applies
to both `track.change`, which carries the raw station title and reads the
stream title from the player, and `playback.state`, which already carries the
split display, so the card does not flip between the two events.

Paused, stopped, and hidden playback clear the card. Discord cannot freeze an
activity timer, so clearing on pause is the reliable behavior; resuming
publishes a new state with a fresh timeline anchor. Hiding clears a shown card
immediately and suppresses connections and publishing until presence is shown
again. The hidden flag lives in Cliamp's plugin store under `presence_hidden`;
a store read failure is logged once per distinct failure and keeps publishing.

The card is re-sent when its rendered identity changes: status, title, artist,
album, stream title, duration, timeline start, stream/live flags, resolved
artwork, or links. It is also refreshed every 15 seconds while connected. A
newly resolved artwork URL re-runs the artwork step for the same track without
re-anchoring the timeline; a path or provider cover change can do likewise
because the artwork key includes the player cover URL.

A successful publish of a playing track shows
`Broadcasting to Discord: Artist - Track (Album)` in Cliamp's status line for
20 seconds, or until another status message replaces it. The album and its
parentheses appear only when an album exists, and the same line is not
repeated immediately after a seek or duplicate event.

## Artwork sources and precedence

The card image is chosen by this precedence:

1. a thumbnail derived from the playback path;
2. the cover Cliamp carries in `album_art_url`;
3. a provider-owned track cover declared by the provider artwork layer
   (currently SoundCloud's public oEmbed document);
4. a Last.fm album image when an API key is configured and resolves one;
5. an album-level Cover Art Archive image from MusicBrainz;
6. the configured Discord application asset `large_image` (default `cliamp`).

The sources cost different amounts and are consulted in cost order where
possible. Last.fm is asked first when a key is configured because its exact
pages are user-chosen and its response can carry both pages and image, then
the player and provider-specific artwork sources are checked for an image, then
MusicBrainz is asked only for what is still missing. The image precedence above
still holds: a player or provider-specific cover replaces a Last.fm image, and
both outrank MusicBrainz. The merge is per field, so an image from one source
never drops pages supplied by another.

**Derived thumbnail.** A YouTube or YouTube Music watch URL, or a `youtu.be`
URL, with a valid 11-character video id yields
`https://i.ytimg.com/vi/<id>/mqdefault.jpg`. `mqdefault` is the variant that
always exists and is clean 16:9. No request is made for it.

**Player cover.** `album_art_url` from playback state is carried into the
state unless it is empty, longer than 8192 bytes, or a `data:` URL. It is
published only when it is HTTPS, carries no credential, and names one of the
allowlisted artwork hosts:

`i.scdn.co`, `thumbnailer.mixcloud.com`, `resources.tidal.com`,
`avatars.yandex.net`, `static.qobuz.com`, `p1.music.126.net` through
`p4.music.126.net`, and `i1.sndcdn.com` through `i4.sndcdn.com`.

The host match is exact after lowercasing; a suffix match would accept a
lookalike domain. The allowlist and each host's provider owner live in
`internal/provider`. Podcast artwork from a publisher's feed, self-hosted
server covers, and embedded `file://` art are therefore refused and fall
through to the catalogs. The allowlist grows only for a host whose URLs are
public by construction and confirmed against a real response.

**Provider-owned artwork sources.** Provider-specific network sources declare
their placement and return a candidate image, which the generic resolver
accepts only after the provider cover-host gate. Today the only such source is
SoundCloud's public oEmbed document: only a SoundCloud track page asks
`https://soundcloud.com/oembed` for the track's `thumbnail_url`. The image is
accepted only on an `i1`-`i4.sndcdn.com` host. A 404 means the track is private
or gone, not a service failure; any other non-200 answer is reported as
`SoundCloud returned HTTP ...`. The implementation and its cache live under
`internal/provider/artwork`, outside the generic artwork merge.

**Last.fm.** Lookup runs only when `plugins.discord-rpc.lastfm_api_key` is
configured. The plugin calls `track.getInfo` with the API key and reads the
track's public page, the artist's public page, and the largest valid HTTPS
image in the album image list. Each returned page URL must be HTTPS and name
a host; credential-bearing or hostless values, including a port-only
authority such as `https://:443/`, are dropped without costing the image or
the other page. A refusal from Last.fm is reported with
Last.fm's own code and message, such as `Last.fm error 33: Pro Required -
...`, whether it arrives in an HTTP 200 error object or a non-200 body. A
refusal costs only Last.fm's contribution; the resolver falls through to the
keyless sources and reports the error beside the merged answer.

**MusicBrainz and Cover Art Archive.** MusicBrainz is the keyless residue
catalog. The plugin searches recordings when a catalog page is still needed and
no carried cover already settles a track without a provider page, when a
route-less provider still needs an exact artist link for a nonblank artist, or
when no cheaper publishable image exists. It accepts only scores at or above
60, prefers an exact title match and a release group on ties, and builds
recording and artist pages from the returned identifiers. A provider track page
always wins over the recording page. For a provider with no artist search route
(Tidal, Yandex Music, Qobuz, NetEase, Mixcloud), an exact MusicBrainz artist
page fills an otherwise empty artist link when the lookup searches MusicBrainz;
a covered track makes no catalog request. For an image, the plugin asks the
Cover Art Archive for the chosen release group's `front-500` with `HEAD`; a 2xx
or redirect status means an image exists, a 404 means no front image and is not
an error, and other statuses are reported. The published URL is always
constructed from the Cover Art Archive root, never taken from a redirect
`Location`. MusicBrainz pages come from identifiers, not constructed slugs, and
the track title is never linked to a search page.

**Fallback asset.** When every source misses, the card shows the configured
`large_image` asset (default `cliamp`) with `large_text` (default `Cliamp`, or
the album/stream tooltip when one exists). A station-only live stream uses
`Live Radio` as its state and omits the fallback `large_text`, because Discord
renders state and `large_text` as separate lines. When an artwork URL is
resolved, the asset's `large_image` is that URL and `large_text` is the album
or stream tooltip.

**Incremental lookup.** `artwork.Lookup` makes at most one HTTP request per
guest callback and never sleeps or starts goroutines. A derived thumbnail is
reported immediately before any request; a path without one is reported once
the merge completes or updates as catalog answers arrive. Each report is a
complete merged answer. If a lookup finishes with no image while the track is
still playing, it retries after 15 seconds.

**Covered tracks.** A track is marked covered when the playback path identifies
a provider page and either a derived thumbnail or a usable player cover is
already present, independent of whether the artist is blank or the provider has
an artist search route. Covered tracks skip Last.fm, provider-owned artwork
sources such as SoundCloud oEmbed, and MusicBrainz entirely, because the
provider track page outranks catalog track pages and the image is already
known. A covered request whose image turns out to be unusable falls back to the
normal merge.

**Station-only live streams.** A live stream with no artist and no stream title
has no song identity: its only title is the station label. The lookup stops
after the free path-derived thumbnail step and publishes the configured
fallback asset without asking Last.fm, MusicBrainz, or provider artwork sources.
A live stream whose stream metadata names a song keeps the normal lookup.

## Catalogs and caching

All caches are in process memory, are pruned when entries are written, and
are lost on reload. Responses are capped at 1 MiB. Request failures never log
a Last.fm URL containing the API key.

| Source | Trigger | Cached answer | TTL |
| --- | --- | --- | --- |
| Last.fm | API key set and track not covered | image, track page, artist page keyed on lowercase trimmed artist and title, with trimmed values sent to the API | 1 hour when an image is returned; otherwise 30 seconds |
| SoundCloud | SoundCloud track path and no image yet | image keyed on the canonical track URL | 1 hour for an image; otherwise 30 seconds |
| MusicBrainz search | not covered and a catalog page or route-less provider artist link is still needed, or no image is known | recording/artist pages and release group keyed on lowercase trimmed artist and title | 1 hour when a recording match is returned; otherwise 30 seconds |
| Cover Art Archive | image still missing after search | front image keyed on release group id | 1 hour for an image; otherwise 30 seconds |

A failed or empty answer is held on the short retry window, like a miss, so a
transient provider failure is not requested on every track change. On
`track.change`, lookup state resets for the new track; on the same track, a
missing image is retried after 15 seconds while playback remains visible.

MusicBrainz allows one request per second per IP and answers bursts with 429
or 5xx. Requests are serialized and paced to at least one second apart across
all lookups, and the blocking resolver retries a retryable response once after
the interval. The Wasm guest uses single-attempt requests and asks its timer to
wait for the pace interval before the next callback, so a guest callback never
sleeps or retries internally; a failed request is reported and cached as a miss
like any other failure.

Errors from a catalog are joined and reported beside the merged artwork
answer, not instead of it. The engine logs each distinct error once until the
error changes, and clears the latch when catalog pages resolve.

## Provider support

The providers Cliamp offers and what the card does with each. The closed
inventory in `internal/provider` names all 26 sources, owns each linkable
source's URL and cover-host policy, and records a status and reason for every
source that must not publish a link.

| Category | Provider | Artwork | Track link | Artist link |
| --- | --- | --- | --- | --- |
| Streaming | Spotify | from Cliamp | provider page | provider search |
| Streaming | YouTube | video thumbnail | provider page | provider search |
| Streaming | YouTube Music | video thumbnail | provider page | provider search |
| Streaming | SoundCloud | SoundCloud oEmbed | provider page | provider search |
| Streaming | Tidal | from Cliamp | provider page | catalog |
| Streaming | Yandex Music | from Cliamp | provider page | catalog |
| Streaming | Qobuz | from Cliamp | provider page | catalog |
| Streaming | NetEase | from Cliamp | provider page | catalog |
| Streaming | Mixcloud | from Cliamp | provider page | catalog |
| Streaming | iBroadcast | MusicBrainz | — | catalog |
| Streaming | Telegram | MusicBrainz | — | catalog |
| Streaming | Bandcamp | MusicBrainz | — | catalog |
| Streaming | Bilibili | MusicBrainz | provider page | catalog |
| Self-hosted | Plex | MusicBrainz | — | catalog |
| Self-hosted | Jellyfin | MusicBrainz | — | catalog |
| Self-hosted | Emby | MusicBrainz | — | catalog |
| Self-hosted | Navidrome | MusicBrainz | — | catalog |
| Self-hosted | Lyrion | MusicBrainz | — | catalog |
| Self-hosted | Audiobookshelf | MusicBrainz | — | catalog |
| Local | Local files | MusicBrainz | — | catalog |
| Local | M3U and PLS | per entry | per entry | per entry |
| Local | SSH | MusicBrainz | — | catalog |
| Radio | Internet radio | MusicBrainz for songs | — | catalog |
| Radio | cliamp radio | MusicBrainz for songs | — | catalog |
| Podcasts | Podcasts | Last.fm only | — | catalog |
| Podcasts | Xiaoyuzhou | Last.fm only | — | catalog |

`from Cliamp` is the cover the playback state carries on an allowlisted host.
`video thumbnail` is derived from the video id. `SoundCloud oEmbed` is the
track's own cover from the provider's public document. `MusicBrainz` means no
keyless provider-specific image is available: the card uses a publishable
player cover if one exists, then a Last.fm image when a key resolves one, then
an album-level Cover Art Archive image. `Last.fm only` means a podcast episode,
which MusicBrainz does not catalog; without a Last.fm image the card falls back
to the configured asset. `MusicBrainz for songs` means a radio stream uses the
catalog only when its stream metadata names a song; a station-only live stream
uses the configured fallback asset. `per entry` applies to an M3U or PLS
playlist, which has no identity of its own: Cliamp resolves each entry to its
own playback path (a local file, a stream URL, or a provider URL), and each
entry gets that path's artwork and links. In a link column, `catalog` is
Last.fm's exact page when a key resolves one, then MusicBrainz's exact page or
its search, so the artist stays linkable without a key. `provider search` is
the service's own search for the artist's name. Bilibili video paths are
rebuilt onto the canonical public video page from a validated BV id and
optional numeric multipart part;
its thumbnails are not derivable from the BV id and no stable keyless image
source has been verified, so its artwork stays on the catalog fallback. A dash
means no public provider page is published: a local file has no public page, a
podcast episode and a radio stream have no stable public identity, Xiaoyuzhou's
episode page is resolved to a CDN audio URL before the plugin sees it, and
private or self-hosted library paths resolve through URLs that can carry a live
credential. `Internet radio` covers your own stations, and `cliamp radio`
covers Cliamp's built-in channels. `YouTube (All)` is Cliamp's third YouTube
choice and uses the same video URL and card treatment as YouTube; it lists every
playlist, music and video alike, while YouTube and YouTube Music keep to one
kind each.

## Card links

The title and the artwork link to the track's page: the provider's own page
when the playback path identifies one, otherwise the catalog's exact page when
a lookup resolved one, otherwise neither is linked. A search page is never used
for the title or artwork link.

The first button is an optional, user-configured static CTA. When both
`cta_label` and `cta_url` are set and valid, every card carries that button
ahead of the fixed app button:

- `cta_label` is trimmed and must be 1-32 characters, with no control
  characters;
- `cta_url` is trimmed and must be an HTTPS URL with a non-empty host, no
  embedded credentials, no whitespace, and at most 512 characters;
- set both fields or neither. If one field is missing or either value is
  invalid, the custom button is omitted and the plugin logs a warning once
  when the engine is created;
- the configured label and URL are static for every track, with no per-track
  placeholders.

The second button is always `Run Cliamp in your terminal`, linking to
<https://www.cliamp.stream/>. Discord renders at most two buttons, so a card
carries either the custom button and the app button, or the app button alone.
The card no longer builds a dynamic `Open in <destination>` track button; the
title and artwork keep the track page link and the artist line keeps the artist
link. The destination's display name is not part of the card payload.

The artist link has its own precedence. No artist identifier exists in the
pipeline, so the provider can only offer a search. The artist links to the
provider's artist search when the playback path identified a provider with a
confirmed search route (Spotify, YouTube, YouTube Music, SoundCloud); otherwise
to the exact artist page a catalog supplied (Last.fm first, then MusicBrainz,
including the MusicBrainz artist page filled for a route-less provider);
otherwise to a MusicBrainz artist search for the name. A blank artist leaves
the state line unlinked. The provider search outranks an exact catalog page
because a player using that provider should send the artist link to the same
service as the title and artwork.

Public links are produced by allowlists rather than by rewriting untrusted
values. `internal/provider` holds the closed registry of all Cliamp sources;
its linkable entries recognize three mechanisms, each guaranteeing less than
the one before it:

- **URI translation:** `spotify:track:<id>`, `spotify:episode:<id>`,
  `tidal://track/<id>`, `yandex:track:<id>`, and `qobuz://track/<id>` are
  translated after the identifier passes its charset check (base62 for
  Spotify, decimal for Tidal, Yandex, and Qobuz). Cliamp v3's
  `plugin://tidal/<id>`, `plugin://yandex/<id>`, and `plugin://qobuz/<id>`
  paths from the official provider plugins are translated the same way: the
  plugin id is allowlisted and the track id must still be bare decimal, so a
  percent-escaped id is refused. The legacy forms remain so saved tracks from
  older Cliamp versions keep their links; any other `plugin://` id is refused.
- **URL rebuild:** YouTube, YouTube Music, and `youtu.be` watch URLs require a
  valid 11-character video id and are rebuilt onto the canonical host with only
  that id. NetEase URLs require the song route or plain song id and are rebuilt
  as `https://music.163.com/song?id=<id>`, dropping fragments and extra
  parameters. Bilibili `/video/BV...` URLs require a 12-character BV id (a
  Base58 suffix) and an optional positive numeric part `p`; they are rebuilt as
  `https://www.bilibili.com/video/<BV id>` (with `?p=<part>` when present),
  dropping fragments and other query parameters.
- **Page pass-through:** SoundCloud and Mixcloud track pages have the path
  slug as their identity. Their canonical host, exact two-segment path, slug
  charset, and reserved namespace segments are checked; query and fragment are
  dropped, and the published URL is constructed from the checked segments.

Every candidate link must also pass the shared rule: HTTPS and no credential
in the authority. A path matching none of these mechanisms is published
nowhere. Local filenames, radio stream URLs, and credential-bearing stream
URLs from private or self-hosted servers never reach the Discord payload.
Catalog pages are not constructed from artist and title slugs: Last.fm pages
come only from a lookup response, MusicBrainz pages from returned identifiers,
and Cover Art Archive URLs from the configured archive root. Search URLs
escape the artist name for their destination.

## Failure behavior

- **State withholding:** an event with no usable status, a failed live read,
  or an undecodable event is logged and recorded, and leaves the previous
  activity unchanged. A state with no title and no live stream metadata is
  treated as not playing and clears the card.
- **Discord connect failure:** candidate discovery tries endpoints in small
  batches with bounded connect, handshake, read, and write timeouts. A failed
  discovery logs `connect to Discord: ...` once per distinct error and retries
  with exponential backoff from 1 second up to 15 seconds while playback is
  active. Once Discord is available the plugin reconnects on its own.
- **Activity request failure:** a failed request closes the connection so the
  next attempt starts clean, logs the failure, and schedules reconnection with
  the same backoff. A timeout is bounded at two seconds.
- **Discord rejection:** if Discord reads a `SET_ACTIVITY` request and rejects
  its contents, the connection stays open, the failure is logged once per
  distinct rejection, and the same card is not resent for 15 seconds. The last
  accepted activity remains on the card. A later successful send clears the
  rejection latch.
- **Invalid frames:** an oversized or undecodable Discord frame fails the
  current connection or request, is logged, and triggers the normal reconnect
  path rather than publishing a corrupt activity.
- **Host IPC failure:** any non-capability IPC error fails the connection and
  enters the reconnect path. A host read timeout returns empty data with
  `eof: false` and does not by itself kill a healthy stream.
- **Missing local IPC capability:** when a host call reports an unknown host
  method or missing `ipc` permission, the engine latches unsupported, cancels
  its timer, stops connecting, and logs that Cliamp v3.1.0 or newer with
  plugin local IPC support is required. The decision is based on host
  capability errors, never on a Cliamp version string.
- **Missing allowlist:** a host `ipc allowlist required` failure is a connect
  failure, appears in the log and last error, and retries with backoff until
  the allowlist is fixed and Cliamp is restarted.
- **Hidden mode:** hiding clears any shown card and suppresses new connections
  and publishes. The engine still keeps enough state to publish immediately
  when shown again.
- **Shutdown:** `app.quit` attempts a bounded clear with up to eight short
  request pumps before closing the connection, so an unanswered clear cannot
  hang shutdown.
- **Timer failure:** a failed `timer.after` call is logged once until it
  succeeds; no further steps can be driven until the host accepts a timer
  again or another event arrives.
- **Presence and diagnostics stores:** a presence-store read failure is logged
  once per distinct error and does not disable publishing. A diagnostics-store
  write failure is logged and never replaces the publish result that caused
  the attempt.
- **Provider failures:** Last.fm refusals, provider-owned artwork source errors
  such as SoundCloud failures, and MusicBrainz failures are reported beside the
  merged artwork answer and logged once per distinct error; the card still
  publishes with whatever sources succeeded.
- **Invalid custom CTA:** a half-configured, overlong, or non-HTTPS custom
  button is logged as a warning once when the engine is created and omitted
  from every card; the fixed app button and the rest of the activity still
  publish.

## Diagnostics data

The plugin keeps one identity-free record under the `diagnostics` store key.
Its JSON fields are:

- `plugin_version`: release that wrote the record;
- `status`: last known player status;
- `publishable`: whether a state could be published;
- `last_publish_ms`: host Unix milliseconds of the last successful publish;
- `last_error`: last publish error, empty after a successful publish;
- `updated_ms`: host Unix milliseconds when the record was last updated.

The record contains no track title, artist, album, path, or credential. Every
publish attempt folds into it. It is saved when its durable content changes
(ignoring the two timestamps), and otherwise at most once per 60 seconds,
because playback updates arrive every second and the host replaces the store
value atomically on each write.

`cliamp plugins call discord-rpc status` prints plugin version, live player
status (falling back to the last recorded status with `(last recorded)`, or
`unknown`), whether the current state is publishable and why not, the last
successful publish in UTC RFC 3339 or `never`, and the last error (`none`,
the stored error, or `unavailable (...)` if the record could not be read).

`cliamp plugins call discord-rpc check` prints the same facts as passing or
failing lines: `status`, `snapshot`, `last publish`, `last error`, and `result`.
The `snapshot` label is the publishable line's compatibility name. `result`
is `ok` only when the live player state has a status, the current state is
publishable, and the stored record loaded with no last error; otherwise it is
`attention`. A failing check still returns its report rather than an error.

`Alt+S` opens the diagnostics screen with the in-memory track name (or `none`),
whether presence is visible or hidden, and the same status, publishability,
last publish, and last error rows. The track name appears only on this screen,
never in the durable record.
