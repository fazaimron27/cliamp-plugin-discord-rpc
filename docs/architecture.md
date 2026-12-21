# Architecture

Cliamp Discord RPC ships as one sandboxed WebAssembly plugin hosted by Cliamp.
The plugin reads playback events, resolves optional artwork through the host
`http` service, speaks Discord's handshake and framing over the host's raw
local IPC service, and updates the card while Cliamp runs. The current user
contract is in the [README](../README.md); playback, artwork, catalog, link,
and failure behavior are in [Behavior](behavior.md).

## Data Flow

```text
Cliamp v3.1.0+ with plugin local IPC + discord-rpc.wasm
  playback events -> plugin state builder -> incremental engine
    -> host http.request
         -> Last.fm track.getInfo (optional artwork catalog)
         -> provider/artwork SoundCloud oEmbed (SoundCloud paths only)
         -> MusicBrainz recording search (artwork catalog)
            -> Cover Art Archive front-500
    -> host ipc.connect/read/write/close -> Discord SET_ACTIVITY
    -> host timer.after -> next engine step
  status/check commands, diagnostics screen, key toggles
```

The root-level `discord-rpc.wasm` is the single artifact Cliamp installs from
this repository. Its embedded manifest declares `keymap`, `ui`, `http`, and the
exact `ipc:<pattern>` grants for the Discord endpoints the plugin may reach.
Cliamp validates those permissions before loading the guest and checks them
again at each IPC call. Connections also require a matching entry in
`[plugins] allowed_ipc` in `config.toml`, which Cliamp reads at startup.
Allowlist entries are path patterns without the manifest's `ipc:` prefix, so
`allowed_ipc = ["$XDG_RUNTIME_DIR/discord-ipc-*"]` pairs with the manifest's
`ipc:discord-ipc-*` grant. Both checks must match the resolved endpoint.

## Local IPC Host Contract

Cliamp provides four permission-gated byte-stream calls:

- `ipc.connect` resolves a requested endpoint against the manifest's
  `ipc:<pattern>` grants, opens the Unix socket or Windows named pipe, and
  returns a connection ID plus Cliamp's PID.
- `ipc.read` and `ipc.write` transfer chunks with bounded timeout and size
  limits.
- `ipc.close` releases one connection.

Patterns are restricted to user runtime/temp roots and Windows named pipes,
allow a wildcard only in the final segment, reject escapes and TCP paths, and
refuse Cliamp's own `cliamp.sock`, `.pid`, and `.lock` files. They are
re-checked after resolving symlinks. A plugin can hold at most eight IPC
connections, and each read or write is capped at 1 MiB. Cliamp closes the
plugin's IPC connections when the plugin stops, reloads, or closes.

The host carries only raw bytes. `internal/discord` implements Discord's
handshake, frame codec, request correlation, ping/pong replies, activity
clearing, candidate endpoint discovery, and reconnect logic. When the host
rejects a byte-stream call as an unknown method or missing permission, the
engine latches unsupported, cancels its timer, stops connecting, and logs that
Cliamp v3.1.0 or newer with plugin local IPC support is required. That decision
is based on host capability errors, never on a Cliamp version string.

## WebAssembly Plugin

`plugin/` is a Go WASI reactor built with Cliamp's ABI 1 SDK. It subscribes to
the five events `app.start`, `track.change`, `playback.state`, `player.seek`,
and `app.quit`, handles the host timer callback, and exposes the `status` and
`check` commands plus the `alt+d` and `alt+s` key bindings declared in
`plugin/plugin.json`.

The manifest requests `keymap` for the two key bindings, `ui` for the
diagnostics screen, `http` for artwork lookups, and the exact `ipc:<pattern>`
grants for Discord discovery. Other calls the plugin makes — `config`, `log`,
`ui.message`, `ui.screen`, `time`, `store.*`, `player.get`, `track.get`,
`http.request`, `timer.*`, and the `ipc.*` calls — are implicit host access or
gated by a declared permission. The IPC patterns are generated from the Discord
endpoint table in `plugin/internal/discord`, so the manifest cannot grant less
or more than the client can reach.

The engine in `plugin/internal/engine` is incremental: each event or timer
callback performs one bounded host IPC operation, one HTTP fetch, or one state
transition, then schedules a single `timer.after` for the next step. The
artwork resolver's blocking `Resolve` drives the same `Lookup` state machine as
the guest's one-request-at-a-time steps, with the guest pacing MusicBrainz
through the timer without sleeping inside a guest callback. The Discord client
buffers partial reads, correlates replies by nonce, answers pings, tries
candidate endpoints in small batches, and keeps backoff state across callbacks.
Shutdown sends a bounded activity clear before closing the connection.
Behavior-level details and failure rules live in [Behavior](behavior.md).

## Repository Layout

```text
cliamp-plugin-discord-rpc/
├── README.md
├── discord-rpc.wasm          committed release artifact
├── docs/
├── plugin/
│   ├── go.mod
│   ├── plugin.json           manifest: ABI, events, commands, permissions, keys, fields
│   ├── setup.json            Cliamp setup form metadata
│   ├── main_wasip1.go        ABI entry, dispatch, key bindings
│   ├── runtime_wasip1.go     lazy engine, event/timer/presence/quit wiring
│   ├── host_wasip1.go        Cliamp host adapters and config defaults
│   ├── version.go            release pin and package doc
│   ├── eventstate.go         playback event and live-source state builder
│   ├── announcement.go       status-line announcement rules
│   ├── presence_toggle.go    stored presence flag and toggle
│   ├── internal/
│   │   ├── artwork/          source merge, catalogs, allowlist, incremental lookup
│   │   ├── diagnostics/      durable record, status/check/screen rendering
│   │   ├── discord/          endpoints, framing, client lifecycle
│   │   ├── engine/           incremental presence state machine
│   │   ├── playback/         state contract and keys
│   │   ├── presence/         Discord activity payload builder
│   │   └── provider/         source registry, path and cover-host allowlists
│   └── sdk/
│       └── abi_wasip1.go     ABI 1 guest marshalling and exports
└── THIRD_PARTY_NOTICES.md
```

The root package files end in `_wasip1.go` where they are WASI-only; Go's
filename suffix selects the WASI build without a separate build tag. `plugin/`
is a nested Go module. `plugin/discord-rpc.wasm` is local build output and is
ignored by Git; the root `discord-rpc.wasm` is the tracked artifact.

## Go Packages

The guest module under `plugin/` implements the plugin:

- `plugin/main_wasip1.go` registers the ABI handler, dispatches events,
  commands, keys, and timers, and opens the diagnostics screen.
- `plugin/runtime_wasip1.go` owns the lazy engine instance, converts the
  presence store flag into hidden state, forwards playback events and timers to
  the engine, records publish results, and emits status-line announcements.
- `plugin/host_wasip1.go` adapts Cliamp host services (`ipc.*`, `http.request`,
  `config`, `log`, `timer.*`, `player.get`, `track.get`, `time`, `store.*`) to
  the engine, diagnostics, presence toggle, and event state builder.
- `plugin/version.go` holds `pluginVersion`, the release authority read by the
  manifest test, release guard, and diagnostics and user-agent pins.
- `plugin/eventstate.go` assembles one complete `playback.State` from an event
  and the live player/track reads, enforcing event-field precedence and
  withholding states without a status.
- `plugin/announcement.go` holds the status-line wording and duration rules.
- `plugin/presence_toggle.go` implements the stored `presence_hidden` flag,
  `Alt+D` toggle behavior, and the report-once warning latch.
- `plugin/internal/engine` is the incremental state machine: timeline anchors,
  activity keying, artwork stepping, Discord lifecycle, backoff, hidden/idle
  handling, bounded shutdown, and unsupported-host latching. Its files separate
  `activity.go` (desired card and links), `artwork.go` (lookup driving),
  `connection.go` (connect and request outcomes), `timeline.go` (anchor
  tracking), and `warnings.go` (latches).
- `plugin/internal/artwork` owns the generic artwork merge and general catalogs.
  `allowlist.go` delegates cover validation to the provider cover-host gate,
  `fetch.go` is the host HTTP seam, `source.go` defines the generic
  `ProviderSource` contract and placement, `resolver.go` and `lookup.go` merge
  and step sources, and `lastfm.go` and `musicbrainz.go` implement the general
  catalogs and caches. The core never names a provider-specific artwork source.
- `plugin/internal/provider/artwork` implements provider-owned artwork sources
  against that generic contract. `soundcloud.go` owns SoundCloud's public
  oEmbed lookup and cache, and `registry.go` lists the sources in explicit order
  for the engine to compose. Adding a provider source lives in this provider
  boundary and does not edit the artwork merge stages.
- `plugin/internal/diagnostics` owns the identity-free record in `record.go`,
  the shared live reading in `view.go`, command reports in `commands.go`, and
  screen/tabular formatting in `render.go`.
- `plugin/internal/discord` owns endpoint candidates and their matching `ipc:`
  patterns in `endpoints.go`, frame encoding/decoding in `frame.go`, and
  handshake, request correlation, ping/pong, read buffering, and reconnect
  selection in `client.go`.
- `plugin/internal/playback` and `plugin/internal/presence` are shared state and
  Discord activity payload with no host dependency. `plugin/internal/provider`
  is the pure closed 26-source registry: each linkable provider's rules live
  in its own file (`spotify.go`, `tidal.go`, `youtube.go`, `soundcloud.go`,
  etc.), `registry.go` lists them in resolution order, `match.go` holds the
  shared allowlist mechanisms, and `inventory.go` records the non-linkable
  sources with their refusal reasons. It owns per-source path matchers,
  derived thumbnails, artist search decisions, and cover-host allowlists, with
  no network, cache, or host dependency; provider-specific network artwork
  sources live in its `artwork` subpackage.
- `plugin/sdk/abi_wasip1.go` implements ABI 1 on the guest side: host-call
  marshalling and the exported `alloc`, `handle`, and `render` entry points.

## Diagnostics

`plugin/internal/diagnostics` owns the durable diagnostics record, its write
throttle, both command reports, and the diagnostics screen rows. The plugin
constructs the service with `pluginVersion` and a host adapter over
`time`, `player.get`, `store.get`, and `store.set`.

The record lives under the `diagnostics` store key and holds only the plugin
version, player status, publishability, last publish time, last error, and
update time. Every publish attempt folds into it through `RecordPublish`, which
saves when its durable content changes (ignoring the timestamps) or at most
once per 60 seconds because `playback.state` arrives every second and the host
replaces the store value atomically on every write. A store write failure is
logged by the runtime and never replaces the publish result that caused the
attempt.

`status` and `check` share one live reading of the player state and stored
record. `check` keeps the literal `snapshot` row label for output
compatibility; the row reports the publishable verdict. `Alt+S` builds the
diagnostics screen from the same reading plus the hidden flag. The exact
record fields, command output, and screen rows are specified in
[Behavior](behavior.md#diagnostics-data).

## Testing

Every test lives beside the package it tests, in that package's directory.
There is no separate test tree, so the directory a test is found in is the
package it covers. Which of the two test packages it is written as says what it
is allowed to see:

- the **external test package** (`playback_test`, `presence_test`) can reach
  only the exported surface, so a rename or removed symbol inside the package
  cannot silently keep it passing — this is where a contract test belongs;
- the **package itself** (`artwork`, `diagnostics`, `discord`, `engine`,
  `provider`, `providerartwork`, `main`) is for tests that use internals or
  unexported values.

Tests for the root package include:

- `eventstate_test.go`: event-versus-player precedence, field assembly,
  withhold rules, album-art sanitization, and state keys;
- `manifest_test.go`: manifest and setup fields, commands, keys, and
  permission patterns generated from the Discord endpoint table;
- `announcement_test.go` and `presence_toggle_test.go`: status-line wording and
  duration, stored toggle behavior, and warning latches;
- `release_test.go`: version pins, absence of non-plugin release files,
  migration guide strings, and release workflow guards;
- `wasm_artifact_test.go`: the committed root artifact's embedded `cliamp`
  custom section against `plugin/plugin.json` and `pluginVersion`;
- `workflows_test.go`: workflow runners name fixed images rather than floating
  labels.

Package tests cover generic artwork resolution and catalogs, provider-owned
artwork sources, diagnostics record and rendering, Discord framing and client
lifecycle, engine state transitions with injected clocks, timers, and HTTP/IPC
hosts, playback and presence contracts, and provider inventory, path-to-link
allowlists, and cover-host ownership. CI runs formatting, `go test ./...`,
`go vet ./...`, and a `GOOS=wasip1 GOARCH=wasm` guest build; `plugin/` is a
nested module, so all commands run from that directory. With a Cliamp v3.1.0
or newer build and a mock Discord socket or a running Discord client, the
plugin can be exercised end-to-end; Cliamp's own host tests cover the raw IPC
service itself.
