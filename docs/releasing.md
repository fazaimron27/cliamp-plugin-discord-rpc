# Releasing

This document is the release contract: what a version number promises, which
number moves for which change, and how a release is cut. The release workflow
enforces part of it; the rest is review.

It is written for maintainers. Users need the install and update sections of
the [README](../README.md), not this file.

## What a version names

One tag names the whole release. The `cliamp-rpcd` daemon, `discord-rpc.lua`,
and `discord-rpc.wasm` all carry the same number, and the release workflow
refuses a tag that disagrees with `version.Number`. There is no per-half
version.

The number describes the release, not each file. A change that touches only
the WebAssembly plugin still moves the shared version, and the Lua file
changes by one line: its `VERSION` pin. A release can therefore add a
wasm-only feature while a Cliamp 2.x user sees a new version with unchanged
Lua behavior. That is correct. The release shipped; that half did not change.

A plugin and a daemon are supported together when they come from the same
release line, meaning the same major and minor components. `version.Relate`
compares only those two, while `version.Newer` compares all three. The
difference is deliberate, and the patch rule below depends on it.

## The three surfaces

Semantic Versioning leaves "public API" to the project, so this repository
defines it. A version makes compatibility promises for three surfaces:

- **The pairing contract.** The retained IPC topic, the snapshot's fields and
  schema, and the transport semantics (`ipc`, `file`, `state_path`). A daemon
  and a plugin that disagree here do not work together.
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

## Which number moves

| Change | Bump |
| --- | --- |
| Fix, refactor, test, doc, or CI; all three surfaces unchanged | patch |
| New optional field, command, binding, transport, or artwork host | minor |
| A field's meaning, the schema, topic, or transport changes | major |
| A shipped flag, key, or plugin ID is removed with no alias | major |
| Dropping support for a Cliamp line | major |

A release takes the highest bump any of its changes requires. A feature and
its fix in the same release is a minor; a release of only fixes and internal
work is a patch.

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
   - `discord-rpc.lua` (`local VERSION`)
   - `plugin/snapshot.go` (`pluginVersion`)
   - `plugin/plugin.json` (`version`)
   - `install.sh`, twice: the default and the `--version` help
   - `README.md` and `docs/building.md`, in commands and sample output
3. Run the gates the PR template names:

   ```sh
   gofmt -l .
   go vet ./...
   CLIAMP_REQUIRE_LUA=1 go test -race -count=1 ./...
   ```
4. Open the PR from the template, wait for CI, and merge it.
5. Tag the merge commit, not the branch head:

   ```sh
   git tag -a vX.Y.Z -m vX.Y.Z <merge-sha>
   git push origin vX.Y.Z
   ```

   The tag is annotated, and the workflow runs `gh release create
   --verify-tag`, so moving or force-updating it later is not a repair.
6. The workflow compares the tag with `Number`, builds both architectures,
   writes `checksums.txt`, attests the archives, and publishes generated
   notes.
7. Verify the published release before announcing it: the daemon in the
   archive prints the version, the bundled `discord-rpc.wasm` manifest agrees,
   `sha256sum -c checksums.txt` passes, and `gh attestation verify <archive>
   --repo <repository>` passes.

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
alone. The release that added SoundCloud covers changed the Lua file only in
its pin, which is the shared-number rule working as intended.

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
disagrees with `version.Number`. It also scans `README.md` and
`docs/building.md` for any version-shaped string, rejects one that is not the
current release, and compares the README's quoted diagnostic line with what
the command prints. The release workflow separately rejects a tag that differs
from the constant.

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
- [Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/): the shape
  of hand-written notes, for the day these are not generated.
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
