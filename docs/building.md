# Building from source

This is the developer path: it builds Cliamp, the WebAssembly plugin, and —
only for the daemon fallback path — the daemon from checkouts instead of
downloading a release archive. For a normal installation, the
[README](../README.md) is shorter and needs no Go toolchain.

## Requirements

- Git and Go 1.26.12 or newer to build Cliamp.
- Go 1.26 or newer to build the WebAssembly plugin.
- Go 1.25 or newer to build the fallback daemon.
- A Cliamp build that includes plugin local IPC support on `PATH` for
  `plugins build`, `plugins check`, and `plugins test` of the daemonless
  plugin. The manifest declares `ipc:<pattern>` permissions, so an older Cliamp
  build rejects it at build/check time. A stock Cliamp 3 release from before that
  capability only works as the fallback daemon host.

## Build Cliamp

### Daemonless path: build Cliamp with local IPC support

The daemonless plugin needs a Cliamp build that accepts `ipc:<pattern>` manifest
permissions and provides the `ipc.connect`, `ipc.read`, `ipc.write`, and
`ipc.close` host byte-stream service. Use a Cliamp 3 build that carries the
local IPC change, or a checkout with it, and put its binary on `PATH` as
`cliamp`:

```sh
cd <your-cliamp-checkout-with-local-ipc>
go build -o cliamp .
install -Dm755 ./cliamp ~/.local/bin/cliamp
```

Close any running Cliamp process before replacing its executable, then start it
again after installing and trusting the plugin. Confirm that your shell resolves
that binary with `command -v cliamp`.

### Daemon fallback path: build Cliamp from a release tag

The fallback daemon needs Cliamp 3: WebAssembly plugins, the retained plugin event
pub/sub API, and IPC protocol 3 all arrived together. Build the newest v3 release
tag rather than `main`, so the player you test against is a release.

```sh
git clone --branch v3.0.0 --single-branch https://github.com/bjarneo/cliamp.git cliamp-v3
cd cliamp-v3
go build -o cliamp .
install -Dm755 ./cliamp ~/.local/bin/cliamp
cd ..
```

Confirm that your shell resolves the new binary with `command -v cliamp`. If it
still finds an older `cliamp`, that binary is what the daemon will talk to, and
`cliamp-rpcd --preflight` will say so. Older Cliamp builds reject the updated
plugin manifest because it declares `ipc:`, so keep this binary paired with the
2.2 release line's plugin and this daemon.

## Build the fallback daemon

The daemon is only needed for a Cliamp host that accepts the manifest but lacks
or refuses the local IPC capability at runtime. It is also what the 2.2 release
line's plugin talks to on older Cliamp builds.

```sh
git clone --branch v2.2.0 --single-branch \
  https://github.com/fazaimron27/cliamp-plugin-discord-rpc.git
cd cliamp-plugin-discord-rpc
go test ./...
go vet ./...
go build -o cliamp-rpcd ./daemon/cmd/cliamp-rpcd
```

## Build the WebAssembly plugin

The plugin source lives in `plugin/`. It is a separate Go module so its WASI
build does not drag the daemon's dependencies into the guest.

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
the custom sections Cliamp reads. Use the Cliamp build with local IPC support for
this step: its `plugins check` and `plugins test` must accept the manifest's
`ipc:` patterns. The root `discord-rpc.wasm` is the artifact users install; the
copy under `plugin/` is build output and is ignored by Git. Commit the root file
with the source so `cliamp plugins install
fazaimron27/cliamp-plugin-discord-rpc` can fetch it.

The artifact carries the same version as the daemon. When `plugin/plugin.json`
or `plugin/snapshot.go` changes, rebuild and commit the root file in the same
change; a daemon test reads the embedded manifest and fails when the artifact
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

That is the whole daemonless install. Only if you are testing the daemon
fallback, also install the daemon:

```sh
install -Dm755 ./cliamp-rpcd ~/.local/bin/cliamp-rpcd
install -Dm644 ./cliamp-rpcd.service ~/.config/systemd/user/cliamp-rpcd.service
systemctl --user daemon-reload
```

Restart Cliamp after installing the plugin. When you rebuild or edit the plugin
later, approve its new hash again with `cliamp plugins trust discord-rpc`, then
run `cliamp plugins reload discord-rpc` to replace the code in a running player.

To remove a source deployment, run the repository's uninstaller from the same
checkout or specify the matching custom directories:

```sh
./uninstall.sh
```

## Tests

`go test ./...` runs the daemon suite. Three things about it are worth knowing
before you trust a green run:

- The WebAssembly plugin is a separate module, so the daemon's `./...` does not
  reach it. Run its snapshot, diagnostics, manifest, artwork, Discord client,
  engine, release-pin, committed-artifact, and workflow-runner tests directly:

  ```sh
  cd plugin
  go test ./...
  go vet ./...
  ```

- The installer has its own harness. It builds the daemon into a staging
  directory, replaces `cliamp` and `systemctl` with recording stubs, and asserts
  the flags and the preflight gate without a player or a service manager:

  ```sh
  sh test/install_test.sh
  ```

- The tests are laid out by one rule, and which package a test is written as is
  the whole of it: every test sits beside the package it tests, and the external
  test package reaches only the exported surface.
  [Architecture](architecture.md#testing) states the rule.

CI runs the same things you would: `test -z "$(gofmt -l .)"`,
`shellcheck -s sh install.sh uninstall.sh test/install_test.sh
test/build_windows_archive.sh test/build_darwin_archive.sh test/archive_test.sh`,
`go vet ./...`, `go build ./daemon/cmd/cliamp-rpcd`, `go test -race ./...`, the
plugin module's tests and a `GOOS=wasip1` build, and the installer harness.
Testing the daemonless path end-to-end additionally needs a Cliamp build with
local IPC support and a mock Discord socket or a running Discord client. The
release workflow adds smoke steps that install from the packed archives into a
temporary prefix and run `--version`, so a broken archive fails before publish.

## Release pins

The release version is written into more than one file — `version.Number` in
`daemon/internal/version`, the WebAssembly plugin's `pluginVersion` and
`plugin.json`, `install.sh` twice, `install.ps1` twice, the README, the Windows
and macOS install pages, this document, and the release workflow.
`daemon/internal/version/release_test.go` reads them and fails when one
disagrees with `version.Number`, because a stale pin in `install.sh` ships an
archive whose bundled installer downloads the previous daemon. It scans the
four documentation files by name, so a version pinned in a *new* file needs
adding to that list, or it is a pin nothing checks. The migration guide is the
deliberate exception: it names the old and new releases it moves between, so it
is kept current by review instead. There is no Lua pin to move any more.

The plugin module carries its own `plugin/release_test.go` and
`plugin/wasm_artifact_test.go`, so the plugin source, manifest, root artifact,
documentation, and workflow-runner pins stay guarded if the daemon module is
removed. While the daemon remains, the root guards also cover installer and
archive pins; `plugin/workflows_test.go` keeps the pinned-runner check in the
plugin test suite that survives retirement.

The committed `discord-rpc.wasm` carries the same manifest. A plugin-module test
reads its embedded `cliamp` custom section and fails when the artifact's ID,
version, events, or permissions drift from the source. Rebuild and recopy the
artifact whenever `plugin/plugin.json` changes, and at the tag:
`cliamp plugins install` fetches the wasm from `raw.githubusercontent.com` at
that tag, so the committed file is what users download.

Which number moves for which change, and how a release is cut, is the
[release contract](releasing.md). This section only says where the number is
written. A manifest that declares `ipc:` cannot be installed by Cliamp builds
that predate the local IPC permission; keep the old artifact available on its
release tag for those hosts and state the requirement in the release notes.

## Comment convention

Comments are written in one voice across the repository, and that voice is
written down in the [comment convention](comments.md): every file opens with a
comment saying what it is for, nothing is commented inside a function body, and
the reasoning those bodies carried lives either in the doc comment of the
declaration it explains or in the header of the file it governs. The document
also lists the exemptions the tree itself proves are needed, and the parts
deliberately left to review because no syntax tree can judge them. A guard test
in `daemon/internal/style` enforces the mechanical ones, so it runs with the
rest of the suite and a breach cannot land unnoticed.

Both documents exist for the same reason as the release pins above: a rule
nothing reads is a rule that drifts, and a comment convention with no guard is
a preference.
