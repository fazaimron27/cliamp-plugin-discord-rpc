# Releasing

This document is the release contract: what a version number promises, which
number moves for which change, and how a release is cut. The release workflow
enforces part of it; the rest is review.

It is written for maintainers. Users need the install and update sections of
the [README](../README.md), not this file.

## What a version names

One tag names the release: `vX.Y.Z`. The `discord-rpc.wasm` plugin at the
repository root is the only shipped artifact, and its embedded manifest and
`const pluginVersion` in `plugin/snapshot.go` carry the same number. The release
workflow refuses a tag that disagrees with `pluginVersion`. There is no
separate daemon or installer version, and no native archive.

The number describes the plugin adaptation and the Cliamp features it requires.
A major bump may drop support for an older Cliamp line; 3.0 requires Cliamp
`v3.1.0` or newer because `ipc:` manifest permissions and plugin local IPC
arrived in that release. The previous 2.2 line remains on its historical tag for
Cliamp builds that predate the local IPC permission. Within a major, a minor or
patch bump must not raise the minimum Cliamp version or change the manifest's
required permissions without a new migration review.

A plugin release is immutable once tagged: users and Cliamp fetch the committed
wasm at that tag. Fixes ship as a new tag, never by rewriting an old one.

## Cutting a release

1. Decide the new version and update every pin in one change:
   - `pluginVersion` in `plugin/snapshot.go`;
   - `version` in `plugin/plugin.json`;
   - `userAgent` in `plugin/internal/artwork/lastfm.go`;
   - version mentions in `README.md` and `docs/building.md`.

   `plugin/release_test.go` scans those files and fails until they agree. For a
   new major, add or update `docs/migrating-to-<major>.0.md`; the release
   workflow refuses a tag when that guide is missing. Its content is kept
   current by review.

2. Rebuild the artifact with Cliamp v3.1.0 or newer and verify it:

   ```sh
   cliamp plugins build plugin
   cliamp plugins check plugin/discord-rpc.wasm
   cliamp plugins test plugin/discord-rpc.wasm
   cp plugin/discord-rpc.wasm .
   ```

3. Run the same checks CI runs:

   ```sh
   cd plugin
   go test ./...
   go vet ./...
   cd ..
   test -z "$(gofmt -l plugin)"
   ```

   `plugin/wasm_artifact_test.go` verifies that the committed root artifact's
   embedded manifest matches `plugin/plugin.json` and `pluginVersion`. The
   release commit must include the rebuilt `discord-rpc.wasm`.

4. Commit the release change and push an annotated or signed tag `vX.Y.Z`.
   Pushing the tag starts the release workflow. It checks that the tag equals
   `v<pluginVersion>`, checks that the migration guide for that major exists,
   runs formatting, tests, vet, and a WASI build, then publishes the committed
   `discord-rpc.wasm` and its SHA-256 as release assets with generated notes.

5. Verify the published release page and artifact checksum. The release notes
   should state the minimum Cliamp version and, when relevant, the fresh
   `ipc:` approval and `[plugins] allowed_ipc` requirement.

## What users receive

`cliamp plugins install fazaimron27/cliamp-plugin-discord-rpc@vX.Y.Z` fetches
the committed root wasm from `raw.githubusercontent.com` at the tag. The release
page carries the same bytes as an asset and its SHA-256 checksum. Cliamp checks
the plugin's bytes and permissions against its trust record, so a changed
artifact or permission list prompts for approval again. The user allowlist
`[plugins] allowed_ipc` is separate from approval and is read only at startup.

## Compatibility and migration

Cliamp v3.1.0 or newer is required for 3.0 and later plugin releases. Cliamp
builds before v3.1.0 reject the `ipc:` manifest permission before loading the
artifact; those hosts remain on the historical 2.2 release line and its removed
daemon-based installation. There is no daemon in the current tree to release,
and no archive or installer workflow.

Every major release needs a migration guide that covers the changed Cliamp
requirement, the fresh high-risk `ipc:` approval prompt, the `[plugins]
allowed_ipc` entry, cleanup of anything the old release installed, and the
symptom table for errors users will actually see. The guide lives at
`docs/migrating-to-<major>.0.md`.
