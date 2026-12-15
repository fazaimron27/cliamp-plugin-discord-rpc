# Building from source

This is the developer path: it builds Cliamp, the daemon, and the WebAssembly
plugin from checkouts instead of downloading a release archive. For a normal
installation, the [README](../README.md) is shorter and needs no Go toolchain.

## Requirements

- Git and Go 1.26.12 or newer to build Cliamp from a release tag.
- Go 1.26 or newer to build the WebAssembly plugin.
- Go 1.25 or newer to build the daemon.
- Cliamp 3 on `PATH` for `plugins build`, `plugins check`, and
  `plugins test`.

## Build Cliamp from a release tag

2.0 needs Cliamp 3: WebAssembly plugins, the retained plugin event pub/sub API,
and IPC protocol 3 all arrived together. Build the newest v3 release tag rather
than `main`, so the player you test against is a release.

```sh
git clone --branch v3.0.0 --single-branch https://github.com/bjarneo/cliamp.git cliamp-v3
cd cliamp-v3
go build -o cliamp .
install -Dm755 ./cliamp ~/.local/bin/cliamp
cd ..
```

Close any running Cliamp process before replacing its executable, then start it
again after installing and trusting the plugin.

Confirm that your shell resolves the new binary with `command -v cliamp`. If it
still finds an older `cliamp`, that binary is what the daemon will talk to, and
`cliamp-rpcd --preflight` will say so.

## Build the daemon

```sh
git clone --branch v2.1.0 --single-branch \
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

The artifact carries the same version as the daemon. When `plugin/plugin.json`
or `plugin/snapshot.go` changes, rebuild and commit the root file in the same
change; a daemon test reads the embedded manifest and fails when it drifts.

## Install the source checkout

Install the WebAssembly file through Cliamp, which prints the declared
permissions and asks for approval:

```sh
install -Dm644 ./discord-rpc.wasm ~/.config/cliamp/plugins/discord-rpc.wasm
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
  reach it. Run its snapshot, diagnostics, and manifest tests directly:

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
plugin module's tests and a `GOOS=wasip1` build, and the installer harness. The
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

The committed `discord-rpc.wasm` carries the same manifest. A daemon test reads
its embedded `cliamp` custom section and fails when the artifact's ID, version,
events, or permissions drift from the source. Rebuild and recopy the artifact
whenever `plugin/plugin.json` changes, and at the tag: `cliamp plugins install`
fetches the wasm from `raw.githubusercontent.com` at that tag, so the committed
file is what users download.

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
