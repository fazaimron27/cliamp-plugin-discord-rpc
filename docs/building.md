# Building from source

This is the developer path: it builds Cliamp and the WebAssembly plugin from
checkouts instead of installing a release artifact. For a normal installation,
the [README](../README.md) is shorter and needs no Go toolchain.

## Requirements

- Git and Go 1.26.12 or newer to build Cliamp.
- Go 1.26 or newer to build the WebAssembly plugin.
- **Cliamp v3.1.0 or newer** on `PATH` for `plugins build`, `plugins check`, and
  `plugins test`. The manifest declares `ipc:<pattern>` permissions, so an older
  Cliamp build rejects it at build and check time.

## Build Cliamp

The plugin needs Cliamp's plugin local IPC support, which first shipped in
Cliamp v3.1.0. Build that release tag, or a checkout carrying the same local IPC
change, and put its binary on `PATH` as `cliamp`:

```sh
git clone --branch v3.1.0 --single-branch https://github.com/bjarneo/cliamp.git cliamp-v3
cd cliamp-v3
go build -o cliamp .
install -Dm755 ./cliamp ~/.local/bin/cliamp
```

Close any running Cliamp process before replacing its executable, then start it
again after installing and trusting the plugin. Confirm that your shell resolves
that binary with `command -v cliamp` and `cliamp --version`.

## Build the WebAssembly plugin

The plugin source lives in `plugin/`. It is a separate Go module so its WASI
build does not drag in tooling outside the guest.

```sh
cd plugin
go test ./...
go vet ./...
cd ..
cliamp plugins build plugin
cliamp plugins check plugin/discord-rpc.wasm
cliamp plugins test plugin/discord-rpc.wasm
cp plugin/discord-rpc.wasm .
```

`plugins build` compiles the guest and embeds `plugin.json` and `setup.json` in
the custom sections Cliamp reads. Use Cliamp v3.1.0 or newer for this step: its
`plugins check` and `plugins test` must accept the manifest's `ipc:` patterns.
The root `discord-rpc.wasm` is the artifact users install; the copy under
`plugin/` is build output and is ignored by Git. Commit the root file with the
source so `cliamp plugins install fazaimron27/cliamp-plugin-discord-rpc` can
fetch it.

The plugin carries its own release number. When `plugin/plugin.json` or
`plugin/snapshot.go` changes, rebuild and commit the root file in the same
change; a plugin test reads the embedded manifest and fails when the artifact
version, ID, or events drift, and requires its permissions to stay a subset of
the source manifest. The guest tests also derive the expected permission list
from the Discord endpoint table, so adding an endpoint requires updating both
the client and `plugin/plugin.json`.

## Install the source checkout

Install the WebAssembly file through Cliamp, which prints the declared
permissions (including the high-risk `ipc:` patterns) and asks for approval:

```sh
install -Dm644 ./discord-rpc.wasm ~/.config/cliamp/plugins/discord-rpc.wasm
cliamp plugins trust discord-rpc
```

Add the matching user allowlist entry under `[plugins]` in
`~/.config/cliamp/config.toml` and restart Cliamp. The Linux example is
`allowed_ipc = ["$XDG_RUNTIME_DIR/discord-ipc-*"]`; macOS uses
`"$TMPDIR/discord-ipc-*"` and Windows uses the literal string
`'\\.\pipe\discord-ipc-*'`. See
[Install the plugin](../README.md#install-the-plugin) for nested layout
patterns; `cliamp plugins reload` does not reload `allowed_ipc`.

Restart Cliamp after installing the plugin. When you rebuild or edit the plugin
later, approve its new hash again with `cliamp plugins trust discord-rpc`, then
run `cliamp plugins reload discord-rpc` to replace the code in a running player.
To remove a source deployment, run `cliamp plugins remove discord-rpc`.

## Tests

`plugin/` is its own Go module. Run its tests and vet directly:

```sh
cd plugin
go test ./...
go vet ./...
```

The suite covers the playback-state rules, diagnostics, manifest and permission
list, artwork tiers and catalogs, Discord client framing and lifecycle, engine
state machine, release-pin guards, the committed artifact, and the workflow
runner pins. Tests are laid out by one rule: every test sits beside the package
it tests, and the external test package reaches only the exported surface.
[Architecture](architecture.md#testing) states the rule.

Formatting is checked from the repository root with `test -z "$(gofmt -l
plugin)"`. CI runs formatting, the plugin tests and vet, and a `GOOS=wasip1`
guest build. Testing the plugin end-to-end additionally needs Cliamp v3.1.0 or
newer and a mock Discord socket or a running Discord client. The release
workflow checks the tag against the plugin version, verifies the migration
guide exists, runs the same validation, and publishes the committed artifact
with generated notes.

## Release pins

The release version has one authority: `const pluginVersion` in
`plugin/snapshot.go`. The same number is repeated in `plugin/plugin.json`, the
Last.fm and MusicBrainz `User-Agent` in
`plugin/internal/artwork/lastfm.go`, the README, this document, and sample
output. `plugin/release_test.go` reads those files and fails when one disagrees
with `pluginVersion`; it scans the documentation by name, so a version pinned in
a new file needs adding to the list or it is a pin nothing checks. The migration
guide is the deliberate exception: it names the old and new releases it moves
between, and `plugin/release_test.go` verifies that the guide for the current
major exists instead.

The committed root `discord-rpc.wasm` carries the same manifest.
`plugin/wasm_artifact_test.go` reads its embedded `cliamp` custom section and
fails when the artifact's ID, version, events, or permissions drift from the
source. Rebuild and recopy the artifact whenever `plugin/plugin.json` changes
and at the tag: `cliamp plugins install` fetches the wasm from
`raw.githubusercontent.com` at that tag, so the committed file is what users
download.

Which number moves for which change, and how a release is cut, is the
[release contract](releasing.md). This section only says where the number is
written. A manifest that declares `ipc:` cannot be installed by Cliamp builds
before Cliamp v3.1.0; keep the historical 2.2 artifact available on its release
tag for those hosts and state the requirement in the release notes.

## Comment convention

Comments are written in one voice across the plugin, and that voice is written
down in the [comment convention](comments.md): every file opens with a comment
saying what it is for, nothing is commented inside a function body, and the
reasoning those bodies carried lives either in the doc comment of the
declaration it explains or in the header of the file it governs. The convention
is kept by review; the old automated style guard lived in the retired daemon
module, so no syntax-tree check runs over `plugin/` today.
