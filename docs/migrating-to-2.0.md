# Migrating to 2.0

2.0 removes the second way this project used to run. Cliamp 3 loads WebAssembly
plugins only and serves one IPC protocol, so the Lua plugin, the `file`
transport, and the protocol 2 fallback have nothing left to talk to. The daemon
and the plugin are one pairing now, and each half has its own update command.

This guide is for anyone upgrading from 1.x. A fresh install can follow the
[README](../README.md#install) instead.

## Who this affects

- **You run Cliamp 2.x or Cliamp v1.** 2.0 cannot pair with either: the plugin
  it ships is a WebAssembly module, and the daemon speaks protocol 3 only.
- **You run `transport = "file"`.** The state document, its watcher, the
  `--transport` and `--max-age` flags, and the `state_path` key are gone.
- **You have the Lua plugin installed.** Cliamp 3 ignores it, and 2.0 does not
  ship it.
- **Your scripts call `cliamp-rpcd --update`.** In 1.18 it installed both
  halves; in 2.0 it installs the plugin only. Use `--upgrade --update` for both.

If none of those describe you, the upgrade is the ordinary update: `--upgrade`
for the daemon, `--update` for the plugin, and `--upgrade --update` for both.

## What 2.0 removes

- `discord-rpc.lua` and the Lua plugin's contract tests.
- The `file` transport: the state document, the directory watcher, and the
  heartbeat expiry it used to detect a dead Cliamp.
- The `--transport` and `--max-age` flags, and the `state_path` config key.
- The IPC protocol 2 subscription and its fallback.
- The Lua version pin and the tooling that checked it.

The `transport` and `state_path` keys are still read from `config.toml`, but
only so the daemon can say they are ignored. Until you delete them, startup logs
a warning for each and `--check` reports them on its `config` line. They cannot
re-enable anything.

## Before you upgrade

1. Upgrade Cliamp first. 2.0 needs Cliamp 3, and the installer refuses to
   replace anything while it finds an older player. The daemon may be installed
   on a machine that has no Cliamp yet, so an empty machine passes.
2. Check what the daemon sees today. On 1.18:

   ```sh
   cliamp-rpcd --check
   ```

   The `cliamp` line must succeed: if the daemon cannot subscribe to the current
   player, it will not subscribe to Cliamp 3 either, and the plugin install
   would be the second problem rather than the first.
3. Note the plugin's release, from that report's `plugin` line or from
   `cliamp plugins list`. Both halves have to end on the same line.

## Upgrade in one command

From 1.18, name both halves. The daemon goes first, then the plugin through the
Cliamp that owns the socket:

```sh
cliamp-rpcd --upgrade --update
```

`--upgrade` replaces the daemon and its unit, then restarts the service if it
was running. `--update` installs the plugin at the same release, asks the
running player to reload it, and never downloads a daemon. Together they leave
a matched pair. On 2.0 the spelling still means both halves, so it is the
command to keep.

On a 1.17 or older daemon, `--upgrade` does not exist yet. Run
`cliamp-rpcd --update` once; on that line it installs both halves at the newest
release, which is 2.0. From then on use the split commands.

## After the upgrade

1. Remove the two legacy keys, if your `config.toml` has them:

   ```toml
   [plugins.discord-rpc]
   # delete these two lines
   transport = "file"
   state_path = "/home/user/.local/share/cliamp/rpc-state.json"
   ```

   Restart Cliamp and the daemon afterwards, so neither reads the old file once
   more.

2. Confirm the pairing:

   ```sh
   cliamp-rpcd --check
   ```

   A clean report shows `cliamp ok` over IPC v3, a `plugin ok` line saying the
   plugin matches the daemon, `discord ok`, and a `config ok` line with no
   ignored keys.

3. Confirm the player loaded the new file:

   ```sh
   cliamp plugins list
   cliamp plugins logs discord-rpc
   ```

4. Play a track. The card should appear within a second of the first snapshot.

If you installed the daemon but not the plugin, `cliamp-rpcd --update` installs
it, or `cliamp plugins install
fazaimron27/cliamp-plugin-discord-rpc@v2.0.0` does the same by hand.

## Symptom to fix

| Symptom | Cause | Fix |
| --- | --- | --- |
| `this release needs Cliamp 3` from `--preflight` or the installer | the found `cliamp` is 2.x | install Cliamp 3, then rerun |
| `Cliamp IPC response version 2, want 3`, `invalid_version`, or `unknown operation` | a 2.x player serving the socket | upgrade Cliamp and restart it |
| `plugin warn no retained snapshot, so the plugin version is unknown` | no plugin has published since the daemon started | install, trust, or enable the plugin, then restart Cliamp |
| `plugin fail plugin v2.0.0 is not supported by daemon v1.18.0` | one half was upgraded alone | `cliamp-rpcd --upgrade --update` |
| `transport, state_path in ... ignored since 2.0` | leftover 1.x keys | delete both keys and restart |
| `--update` refuses with `install matching halves with: cliamp-rpcd --upgrade --update` | the named target is on another release line | use the combined command |
| `a newer release exists ...; update the plugin with: cliamp-rpcd --update` | the plugin lags the daemon | `cliamp-rpcd --update` on a newer pair |
| Discord shows nothing while `--check` is clean | Discord was started after the daemon | restart Discord; the daemon reconnects |

## Staying on 1.x deliberately

1.18.0 is the last release that carries the Lua plugin, the `file` transport,
and the protocol 2 subscription. It still pairs with Cliamp 2.x, and it is not
getting fixes. If you need it:

- Install the daemon and plugin from the `v1.18.0` tag by hand, not with
  `--update`, which resolves the newest release.
- Keep `transport = "file"` and `state_path` if that is what your Cliamp uses;
  1.18 honors them.
- Ignore the daily release check and `--check`'s `release` line when they name
  2.0. They report what is published, not what this machine should install.

There is no supported rollback after 2.0: tags are immutable, and the update
commands only move forward. Going back means installing the older tag's archive
and plugin by hand from GitHub.
