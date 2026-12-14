# Building from source

This is the developer path: it builds Cliamp, the daemon, and the WebAssembly
plugin from checkouts instead of downloading a release archive. For a normal
installation, the [README](../README.md) is shorter and needs no Go toolchain.

## Requirements

- Git and Go 1.26.5 or newer to build Cliamp from its official `main` branch.
- Go 1.26 or newer to build the WebAssembly plugin.
- Go 1.25 or newer to build the daemon.
- A Cliamp 3 build on `PATH` for `plugins build`, `plugins check`, and
  `plugins test`; Cliamp 3 is the next major release and is not out yet.

## Build Cliamp from main

The default `ipc` transport needs Cliamp's retained plugin event pub/sub API.
The daemon speaks both IPC protocol 3 and protocol 2, so a Cliamp 3 build from
the official `main` branch and a released 2.x build both work.

```sh
git clone --branch main --single-branch \
  https://github.com/bjarneo/cliamp.git cliamp-main
cd cliamp-main
go build -o cliamp .
install -Dm755 ./cliamp ~/.local/bin/cliamp
cd ..
```

`main` is Cliamp 3, the next major release, which loads WebAssembly plugins. It
is not released yet. The current 2.x line loads the Lua plugin and is covered by
the README's [Compatibility](../README.md#compatibility) section.

Close any running Cliamp process before replacing its executable, then start it
again after installing and trusting the plugin.

Confirm that your shell resolves the new binary with `command -v cliamp`. If it
still finds an older `cliamp`, that binary is what the daemon will talk to.

A Cliamp v1 build without the pub/sub API can still run the Lua plugin, over the
`file` transport; the README's
[Choose the playback transport](../README.md#choose-the-playback-transport)
covers that setting. The WebAssembly plugin needs a Cliamp 3 build and always
uses IPC.

## Build the daemon

```sh
git clone --branch v1.17.3 --single-branch \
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
the custom sections Cliamp reads. The root `discord-rpc.wasm` is the artifact
users install; the copy under `plugin/` is build output and is ignored by Git.
Commit the root file with the source so `cliamp plugins install
fazaimron27/cliamp-plugin-discord-rpc` can fetch it.

The port keeps the Lua plugin because Cliamp 2.x still loads it.
`discord-rpc.lua` and `plugin/` produce the same snapshot; change both when the
payload or the announcement changes.

## Install the source checkout

On a Cliamp 3 build, install the WebAssembly file:

```sh
install -Dm644 ./discord-rpc.wasm ~/.config/cliamp/plugins/discord-rpc.wasm
cliamp plugins trust discord-rpc
```

On Cliamp 2.x, install the Lua file instead:

```sh
install -Dm644 ./discord-rpc.lua ~/.config/cliamp/plugins/discord-rpc.lua
cliamp plugins trust discord-rpc
```

Then install the daemon half:

```sh
install -Dm755 ./cliamp-rpcd ~/.local/bin/cliamp-rpcd
install -Dm644 ./cliamp-rpcd.service ~/.config/systemd/user/cliamp-rpcd.service
systemctl --user daemon-reload
```

Restart Cliamp after installing the plugin. When you rebuild or edit the plugin
later, approve its new hash again with `cliamp plugins trust discord-rpc`, then
restart Cliamp. On a Cliamp 3 build, `cliamp plugins reload discord-rpc`
replaces the code in a running player after the new file is approved.

To remove a source deployment, run the repository's uninstaller from the same
checkout or specify the matching custom directories:

```sh
./uninstall.sh
```

## Tests

`go test ./...` runs the daemon suite. Three things about it are worth knowing
before you trust a green run:

- The Lua contract tests need `luajit` and **skip without it**, so a local
  `go test ./...` can pass with the Lua half unrun. `CLIAMP_REQUIRE_LUA=1`
  turns that skip into a failure:

  ```sh
  CLIAMP_REQUIRE_LUA=1 go test -race ./...
  ```

- The WebAssembly plugin is a separate module, so the daemon's `./...` does not
  reach it. Run its snapshot and manifest tests directly:

  ```sh
  cd plugin
  go test ./...
  go vet ./...
  ```

- The tests are laid out by one rule, and which package a test is written as is
  the whole of it: every test sits beside the package it tests, and the external
  test package reaches only the exported surface. [Architecture](architecture.md#testing)
  states the rule and what the Lua harness enforces.

CI runs the same things you would: `test -z "$(gofmt -l .)"`,
`shellcheck -s sh install.sh uninstall.sh`, `luacheck discord-rpc.lua`,
`go vet ./...`, `go build ./daemon/cmd/cliamp-rpcd`, and `go test -race ./...`
with `CLIAMP_REQUIRE_LUA=1` set, plus the plugin module's tests and a
`GOOS=wasip1` build. `luajit` and `luacheck` are not on every machine, so
install them before a local run means as much as CI's.

## Release pins

The release version is written into more than one file — the Lua plugin's
`VERSION`, the WebAssembly plugin's `pluginVersion` and `plugin.json`,
`install.sh` twice, the README, the release workflow, and this document.
`daemon/internal/version/release_test.go` reads them and fails when one
disagrees with `version.Number`, because a stale pin in `install.sh` ships an
archive whose bundled installer downloads the previous daemon. It scans the two
documentation files by name, so a version pinned in a *new* file needs adding to
that list, or it is a pin nothing checks.

The committed `discord-rpc.wasm` carries the same manifest. A daemon test reads
its embedded `cliamp` custom section and fails when the artifact's ID, version,
events, or permissions drift from the source. Rebuild and recopy the artifact
whenever `plugin/plugin.json` changes.

Which number moves for which change, and how a release is cut, is the
[release contract](releasing.md). This section only says where the number is
written.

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
