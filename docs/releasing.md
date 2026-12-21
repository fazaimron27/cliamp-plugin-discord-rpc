# Releasing

This document is the release contract: what a version number promises, which
number moves for which change, and how a release is cut. The release workflow
enforces part of it; the rest is review.

It is written for maintainers. Users need the install and update sections of
the [README](../README.md), not this file.

## What a version names

One tag names the whole release. The `cliamp-rpcd` daemon and
`discord-rpc.wasm` both carry the same number, and the release workflow refuses
a tag that disagrees with `version.Number`. There is no per-half version. The
bundled `install.sh` pins the same line, because it is what a release archive's
own installer downloads. The plugin is now the daemonless path on Cliamp builds
with plugin local IPC support; the daemon remains shipped for runtime fallback
and for the previous release installer on the 2.2 release line.

The number describes the release, not each file. A change that touches only
the WebAssembly plugin still moves the shared version, because the two halves
ship together and are installed together.

A plugin and a daemon are supported together when they come from the same
release line, meaning the same major and minor components. `version.Relate`
compares only those two, while `version.Newer` compares all three. The
difference is deliberate, and the patch rule below depends on it.

## The three surfaces

Semantic Versioning leaves "public API" to the project, so this repository
defines it. A version makes compatibility promises for three surfaces:

- **The pairing contract.** The retained IPC topic, the snapshot's fields and
  schema, and the IPC protocol version. A daemon and a plugin that disagree
  here do not work together. On the daemonless path, the manifest's declared
  permissions are also a contract with the host: a Cliamp build that does not
  know an `ipc:<pattern>` permission rejects the artifact before the guest can
  choose the fallback.
- **The user surface.** `cliamp-rpcd` flags, `config.toml` keys, install
  paths, the plugin ID `discord-rpc`, and the plugin's commands and key
  bindings.
- **The release identity.** The tag, the pins the guard scans, and the
  numbers the handshake compares.

Presentation is not a surface. Presence text, button layout, and the wording
of the terminal announcement may change in a minor, because nothing scripts
against them and the daemon does not read them. A presentation change still
takes the bump its cause takes: fixing what the card says is a patch, and
adding a piece of information to it is a minor.

## When to cut a release

Merging publishes a change to the repository; tagging publishes an artifact.
Most changes need only the first. A release is warranted when a user has to
download something new to get the change, or when the artifact a user already
has is wrong in a way that changes what they do.

`README.md` is bundled into every release archive, so documentation is not
purely a website concern here. That is the one reason a documentation change
can earn a patch: a stale install, uninstall, or compatibility instruction in
a shipped archive can make a user run the wrong command or install the wrong
plugin half. A typo, a reordered section, or an internal document cannot.

| Change | Release? |
| --- | --- |
| Typo, prose, navigation, or internal documentation | no |
| Comments, tests, CI, or a refactor with no behavior change | no |
| A documentation change to an install, uninstall, or compatibility step | patch, when the shipped text is wrong |
| A user-visible fix | patch |
| New capability, additive field, or new artwork host | minor |
| A pairing-contract break or a shipped removal | major |

A change that does not warrant a release is not lost. It stays on `main`, and
the next release carries it; generated notes list the merged PRs either way.
Batch those changes instead of tagging for each one.

A release costs more than a tag. The version is compiled into the daemon,
embedded in the WebAssembly manifest, and pinned in the installer, so every
release produces new artifacts, checksums, and attestations. It also gives
every running daemon a new release to report in its daily check and in
`--check`. That is a fair price for a fix or a feature, and a poor one for a
section that moved.

The history shows both sides. The 1.9.x line cut patch releases for
documentation and CI work, which this section would now batch. 1.16.1
corrected the archive README's Cliamp 3 framing, which it would still
release. The rule is narrower than the older practice, not a description of
it.

When in doubt, ask two questions:

1. Would a user who already installed the current release be worse off
   because of this change? If not, no release.
2. If they would, can the fix wait for the next feature or fix? If so, batch
   it.

Once a release is warranted, the next section picks the number.

## Which number moves

| Change | Bump |
| --- | --- |
| Fix, refactor, test, doc, or CI; all three surfaces unchanged | patch |
| New optional field, command, binding, transport, or artwork host | minor |
| A field's meaning, the schema, topic, or transport changes | major |
| A shipped flag, key, or plugin ID is removed with no alias | major |
| Dropping support for a Cliamp line | major |
| Adding a manifest permission that older Cliamp builds reject (such as `ipc:`) | major when it drops those builds |

Once a release is warranted, its bump is the highest any of its changes
requires. A feature and its fix in the same release is a minor; a release of
only fixes and internal work is a patch.

## Daemonless releases and older Cliamp

The daemonless plugin declares `http` and exact `ipc:<pattern>` permissions.
Cliamp validates the manifest before it starts the guest, so a Cliamp build that
predates the `ipc` permission cannot install or load this artifact; its runtime
snapshot fallback never gets a chance to run. That is a dropped Cliamp line
under the table above, not a transparent minor upgrade: keep the previous
release line and its daemon-based artifact available for those hosts, and ship a
migration guide when a release makes the new manifest the default.

A host that accepts the manifest but lacks or refuses the IPC capability at
runtime can still use the daemon fallback, and the approved `ipc:<pattern>`
list is stored with the trust record. Adding or changing a pattern changes the
approval prompt, so release notes and migration notes must tell users to expect
a fresh high-risk local IPC approval. Approval is only the first check: users
must also add a matching entry under `[plugins] allowed_ipc` in `config.toml`
and restart Cliamp, because the allowlist is read at startup. Release notes and
migration notes must name both checks. `cliamp-rpcd --update` on an older host
must not silently replace a daemon-compatible plugin with a manifest that host
cannot load.

## Why a patch must be mix-safe

The handshake compares major and minor only, and `version.Relate` says why: a
patch difference cannot change the pub/sub payload. That is a rule about
classification, not an accident. A patch may fix behavior, but it may not add,
remove, rename, or reinterpret a snapshot field, a config key, or a transport.
Changing one of those makes the release a minor or a major before it is
tagged.

`version.Newer` still compares all three components, so a patch release is
visible to `--update` and `--check` even though the handshake stays quiet
about it. Quiet in the pairing check, loud in the updater: that is the
intended split.

Additive fields are safe because the decoder is lenient and the schema is
pinned separately. `playback.State` documents the pattern on several fields —
"older plugins omit it" — and the daemon's JSON decoding ignores fields it does
not know. A new optional field is therefore a minor, and an older daemon
reading a newer plugin keeps working.

## Deprecate before removing

A flag, key, or ID that shipped is removed in two steps. The release that
retires it keeps it working and warns once; the next major removes it. A minor
may add a replacement and call the old name deprecated; it may not make the
old name fail.

The 2.0 release is that rule carried out. 1.18.0 is the deprecation release: it
kept the Lua plugin, the `file` transport, and the protocol 2 subscription
working, and it was where the new install flags and the split update commands
could be learned. 2.0 removed all of them, which is a major because it drops
Cliamp 2.x as well as shipped flags and keys. A major that removes a supported
Cliamp line has to ship with a migration guide; the [2.0
guide](migrating-to-2.0.md) is the shape it takes.

Check whether a removal is breaking before labelling it. `--rollback` was
added and removed between two tags, so no release ever shipped it and no user
ever had it. `git tag --contains <commit>` answers that question; a commit
subject does not, even when it says "drop".

## Pre-releases are not supported

The release workflow matches `v[0-9]+.[0-9]+.[0-9]+` only. `version.Newer`
has no pre-release ordering, and `install.sh` and the README name final tags.
An `-rc.1` tag would publish nothing and would be invisible to `--update`.

Supporting one means changing the tag glob, the comparison, and the installer
default together, with SemVer's `-rc.N` precedence written down and tested.
Until then, cut a final release or tag nothing.

## Cutting a release

1. Start from current `main` after the last feature PR has merged, and cut
   `chore/release-vX.Y.Z`.
2. Make one commit, `chore(release): vX.Y.Z`, moving every pin:
   - `daemon/internal/version/version.go` (`Number`)
   - `plugin/snapshot.go` (`pluginVersion`)
   - `plugin/plugin.json` (`version`)
   - `plugin/setup.json` needs and help text, when the runtime requirements or
     permission wording change
   - `install.sh`, twice: the default and the `--version` help
   - `install.ps1`, twice: the default and the `--version` help
   - `README.md`, `docs/building.md`, `docs/installing-windows.md`, and
     `docs/installing-macos.md`, in commands and sample output
   - `discord-rpc.wasm`, rebuilt from `plugin/` with a Cliamp build that
     supports the manifest's permissions so its embedded manifest carries the
     tag and exact `ipc:` patterns

   The committed wasm is not optional: `cliamp plugins install <repo>@<tag>`
   fetches it from `raw.githubusercontent.com` at that tag, so whatever is
   committed is what users download. A release that forgets to rebuild it ships
   a plugin whose manifest names the previous version or requests the previous
   permission list. Before tagging, confirm the root artifact's embedded
   manifest declares the same `http` and `ipc:<pattern>` permissions as
   `plugin/plugin.json`, and that the release notes state the Cliamp local IPC
   requirement, the fresh approval prompt, and the matching `[plugins]
   allowed_ipc` entry users must add and reload by restarting Cliamp.
3. For a major that drops a Cliamp line or a shipped flag, confirm
   `docs/migrating-to-VERSION.md` exists and its symptom table matches what
   the release actually prints. The guide is part of the release, not an
   afterthought.
4. Run the gates the PR template names:

   ```sh
   gofmt -l .
   go vet ./...
   go test -race -count=1 ./...
   ```
5. Open the PR from the template, wait for CI, and merge it.
6. Tag the merge commit, not the branch head:

   ```sh
   git tag -a vX.Y.Z -m vX.Y.Z <merge-sha>
   git push origin vX.Y.Z
   ```

   The tag is annotated, and the workflow runs `gh release create
   --verify-tag`, so moving or force-updating it later is not a repair.
7. The workflow compares the tag with `Number`, builds both Linux
   architectures, both macOS architectures, and the Windows amd64 zip, installs
   the zip on a Windows runner and the arm64 tarball on a macOS runner, writes
   `checksums.txt`, attests the archives, and publishes generated notes.
   Publishing waits for both installs to pass.
8. Verify the published release before announcing it: the daemon in the
   archive prints the version, the bundled `discord-rpc.wasm` manifest agrees
   and lists the expected `http` and `ipc:` permissions, `sha256sum -c
   checksums.txt` passes, and `gh attestation verify <archive>
   --repo <repository>` passes. Smoke-test `cliamp plugins install` from the
   archive against a Cliamp build with local IPC support, or note the previous release
   line in the release notes when testing against an older host.

If a release is wrong, cut the next patch. Tags are immutable, and a moved tag
makes every checksum, attestation, and cached copy disagree at once.

## History

The practice tightened at 1.9.0. From there, the tags match this contract with
one exception; two earlier releases predate it.

| Tag | Shipped | Bump | Under this contract |
| --- | --- | --- | --- |
| 1.1.1 | uninstall workflow (`feat`), security work | patch | minor |
| 1.6.1 | presence CTA link (`feat`), dropped a button | patch | minor |
| 1.11.0 | refactors, tests, docs only | minor | patch |

Two later releases are worth keeping as positive examples. 1.13.0 shipped the
WebAssembly port as a minor, because it added a file and left the payload
alone. 2.1.0 added Windows support the same way: a new archive and installer,
with the plugin and daemon payload unchanged. 2.2.0 did the same for macOS,
adding a launchd agent and its archives without touching the pairing contract.
The release that added SoundCloud covers changed the plugin only in its pin,
which is the shared-number rule working as intended.

The table records the deviations; it does not schedule a retag. A rule that
cannot explain its own history is a rule someone will argue with, and one that
rewrites history is worse.

## Classifying a change

Ask in order and stop at the first yes:

1. Does it change the pairing contract in a way an older half cannot handle?
   Major.
2. Does it remove or rename a shipped flag, key, or the plugin ID? Major,
   unless an alias keeps the old name working until the next major.
3. Does it drop a Cliamp line? Major.
4. Does it add a field, key, command, binding, transport, or provider host
   without changing an existing one? Minor.
5. Otherwise: patch.

Record the type in the PR title, because the release notes are generated from
merged titles: `feat(scope): ...` for a minor, `fix(scope): ...` for a patch,
and `feat(scope)!: ...` for a major. The release PR is
`chore(release): vX.Y.Z`.

## What is enforced

`TestReleasePinsAgreeWithVersionConstant` reads every pin and fails when one
disagrees with `version.Number`. It also scans `README.md`, `docs/building.md`,
`docs/installing-windows.md`, and `docs/installing-macos.md` for any
version-shaped string, rejects one
that is not the current release, and compares the README's quoted diagnostic
line with what the command prints. The release workflow separately rejects a
tag that differs from the constant.

The plugin module's `TestReleasePinsAgreeWithPluginVersion` and
`TestWasmArtifactMatchesTheManifest` cover the pins that remain when the daemon
is retired: `plugin/snapshot.go`, `plugin/plugin.json`, the committed
`discord-rpc.wasm`, the documentation release commands, and the release
workflow. `TestWorkflowRunnersNameTheirImage` lives in the plugin module too,
so the pinned-runner check survives removal of the daemon test tree. The daemon
guard remains authoritative for the installer and archive pins until those
files are retired.

What no test can check is whether the chosen number is the right one, and
whether a removal waited for its major. Those are review.

This file is not scanned for pins. Its version numbers are records of past
releases, and the guard's rule is that only the current release may appear in
a scanned document. Adding this file to that list would make the history
section fail, so it would need an exemption for recorded tags first.

## Sources

The generic rules come from these, in this order:

- [Semantic Versioning 2.0.0](https://semver.org/spec/v2.0.0.html): the three
  definitions, and the rule that compatibility is defined against the
  project's public API.
- [Conventional Commits 1.0.0](https://www.conventionalcommits.org/): the
  type-to-bump mapping and the `BREAKING CHANGE` footer.
- [semantic-release's default
  rules](https://github.com/semantic-release/commit-analyzer): the practice
  that a merge is not a release, and that `docs`, `chore`, `ci`, `test`, and
  `refactor` cut no version.
- [Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/): the
  `Unreleased` section, which batches merged changes until a release is
  warranted, and the shape of hand-written notes.
- [GitHub's generated release
  notes](https://docs.github.com/en/repositories/releasing-projects-on-github):
  what `--generate-notes` does with merged PR titles, which is why the title
  convention is load-bearing.
- [Git's annotated
  tags](https://git-scm.com/book/en/v2/Git-Basics-Tagging): the tag object the
  workflow and `--verify-tag` expect.

Where a generic rule and this repository disagree, the code wins and this
document changes. `version.Relate`'s doc comment is part of the contract, not
a comment about it.
