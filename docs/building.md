# Building from source

This is the contributor path: it builds Cliamp and the WebAssembly plugin from
checkouts instead of installing a release artifact. For normal use, follow the
[README](../README.md); it needs no Go toolchain.

## Requirements

- Git.
- Go 1.26 or newer to build the WebAssembly plugin.
- Go 1.26.12 or newer to build Cliamp.
- **Cliamp v3.1.0 or newer** on `PATH` for `plugins build`, `plugins check`,
  and `plugins test`. The manifest declares `ipc:<pattern>` permissions, so an
  older Cliamp build rejects it at build and check time.

## Build Cliamp

The plugin uses Cliamp's plugin local IPC support, available from
Cliamp v3.1.0. Build that release tag (or a checkout carrying the same local
IPC change) and put its binary on `PATH` as `cliamp`:

```sh
git clone --branch v3.1.0 --single-branch https://github.com/bjarneo/cliamp.git cliamp-v3
cd cliamp-v3
go build -o cliamp .
install -Dm755 ./cliamp ~/.local/bin/cliamp
```

Close any running Cliamp process before replacing its executable, then start it
again after installing and trusting the plugin. Confirm that your shell resolves
that binary with `command -v cliamp` and `cliamp --version`.

## Build and test the plugin

The WebAssembly source lives in `plugin/`. It is a separate Go module so its
WASI build does not drag in tooling outside the guest. Run the checks from the
repository root and the `plugin/` directory:

```sh
test -z "$(gofmt -l plugin)"
cd plugin
go test ./...
go vet ./...
cd ..
cliamp plugins build plugin
cliamp plugins check plugin/discord-rpc.wasm
cliamp plugins test plugin/discord-rpc.wasm
```

`plugins build` compiles the guest and embeds `plugin.json` and `setup.json` in
the custom sections Cliamp reads. Use Cliamp v3.1.0 or newer for this step so
`plugins check` and `plugins test` accept the manifest's `ipc:` patterns. The
root `discord-rpc.wasm` is the artifact users install; the copy under
`plugin/` is local build output and is ignored by Git.

Rebuild and commit the root `discord-rpc.wasm` whenever the plugin source,
manifest, or release version changes, then verify it with `plugins check` and
`plugins test`:

```sh
cliamp plugins build plugin
cliamp plugins check plugin/discord-rpc.wasm
cliamp plugins test plugin/discord-rpc.wasm
cp plugin/discord-rpc.wasm .
```

`plugin/wasm_artifact_test.go` reads the committed artifact's embedded
`cliamp` custom section and fails when its ID, version, ABI, events, or
permissions drift from `plugin/plugin.json`. The guest tests also derive the
expected permission list from the Discord endpoint table in
`plugin/internal/discord`, so adding an endpoint requires updating both the
client paths and `plugin/plugin.json` in the same change. Version pins and the
release contract are in [Releasing](releasing.md).

## Install a source build

Install the built WebAssembly file through Cliamp, which prints the declared
permissions and asks for approval:

```sh
install -Dm644 ./discord-rpc.wasm ~/.config/cliamp/plugins/discord-rpc.wasm
cliamp plugins trust discord-rpc
```

Add the matching `[plugins] allowed_ipc` entry in
`~/.config/cliamp/config.toml` and fully restart Cliamp. The platform table and
nested-layout examples are in the README's
[Install the plugin](../README.md#install-the-plugin) section; `cliamp plugins
reload` does not reload `allowed_ipc`.

After rebuilding or editing the plugin, approve its new bytes with
`cliamp plugins trust discord-rpc`, then run
`cliamp plugins reload discord-rpc` to replace the code in a running player.
To remove a source deployment, run `cliamp plugins remove discord-rpc`.

## Tests and layout

`plugin/` is its own Go module, so run the test and vet commands from that
directory. The suite covers playback state and precedence, diagnostics,
manifest and permission generation, artwork tiers, catalogs, and provider-owned
artwork sources, Discord client framing and lifecycle, the incremental engine,
provider inventory and path-to-link allowlists, release-pin and artifact
guards, and workflow runner pins.

Tests are laid out by one rule: every test sits beside the package it tests,
and external test packages reach only the exported surface.
[Architecture](architecture.md#testing) states the rule. CI runs formatting,
the plugin tests and vet, and a `GOOS=wasip1` guest build; testing the plugin
end-to-end additionally needs Cliamp v3.1.0 or newer and a mock Discord socket
or a running Discord client.

## Comment convention

Comments use one voice across `plugin/`, documented in the
[comment convention](comments.md). Every file opens with a purpose comment
after its `package` clause, nothing is commented inside a function body, and
reasoning lives in the declaration's doc comment or the file header. The
convention is kept by review; no automated syntax-tree check runs over
`plugin/`.
