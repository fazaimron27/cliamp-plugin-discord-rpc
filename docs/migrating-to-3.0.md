# Migrating to 3.0

3.0 ships only the WebAssembly plugin. It reads Cliamp's playback events,
talks to Discord through Cliamp's permission-gated local IPC byte stream, and
fetches optional artwork through Cliamp's `http` service. There is no
`cliamp-rpcd` daemon, native binary, systemd unit, launchd agent, or logon task
to run.

This guide is for anyone upgrading from the 2.x line, before deleting an
existing daemon installation. A fresh install can follow the
[README](../README.md#install-the-plugin) instead.

## Who this affects

- **You run `cliamp-rpcd` or its user service.** That daemon and its
  retained-snapshot fallback are removed in 3.0. The plugin owns Discord IPC
  directly inside Cliamp.
- **Your Cliamp is older than `v3.1.0`.** Cliamp v3.1.0 or newer is required:
  it provides plugin local IPC and accepts the manifest's `ipc:` permissions.
  Older Cliamp builds reject the manifest before loading it. Stay on the
  historical `v2.2.0` release line for those hosts.
- **You run Cliamp 2.x or Cliamp's Lua plugin.** They are not supported in 3.0.
- **Your scripts call `cliamp-rpcd --update`, `--upgrade`, `--check`, or
  `--preflight`.** Those commands are gone. Update the plugin through Cliamp
  and remove the daemon.
- **Your `config.toml` has a `transport = "file"` or `state_path` key under
  `[plugins.discord-rpc]`.** Those keys belonged to the removed daemon; delete
  them.

## Before you upgrade

1. Upgrade Cliamp to `v3.1.0` or newer, then confirm the binary on `PATH` is
   the new one:

   ```sh
   cliamp --version
   command -v cliamp
   ```

2. Note the installed plugin version with `cliamp plugins list`. The plugin
   keeps the same ID, `discord-rpc`, and the same commands, keys, fields, and
   events in 3.0.

3. Keep the Discord desktop client running and signed in. Discord in a web
   browser does not expose the local IPC socket or named pipe.

## Upgrade steps

### 1. Install the plugin

```sh
cliamp plugins install fazaimron27/cliamp-plugin-discord-rpc@v3.0.0
```

Cliamp downloads `discord-rpc.wasm` and shows its SHA-256 and declared
permissions. The manifest asks for `keymap`, `ui`, `http`, and the exact
`ipc:<pattern>` grants for Discord's runtime and temp locations, including
Flatpak and Snap subdirectories and the Windows named-pipe pattern. The README's
[Install the plugin](../README.md#install-the-plugin) section has the full
permission summary.

### 2. Approve the high-risk `ipc:` permissions

Local IPC is a raw byte stream, so Cliamp treats `ipc:<pattern>` as high risk
and lists every exact manifest pattern before approval. The artifact changes in
3.0 because the plugin owns Discord IPC instead of handing snapshots to the
daemon, so a plugin already trusted under 2.x needs fresh approval even though
the permission list is unchanged. Approve the prompt, or re-approve an installed
copy with:

```sh
cliamp plugins trust discord-rpc
```

The manifest permission always includes the `ipc:` prefix.

### 3. Add the user allowlist entry

Approval and the user allowlist are two separate checks. Add a matching entry
under `[plugins]` in `~/.config/cliamp/config.toml`, merging it with any
existing `[plugins]` section. The Linux entry is:

```toml
[plugins]
allowed_ipc = ["$XDG_RUNTIME_DIR/discord-ipc-*"]
```

`allowed_ipc` entries are path patterns and do **not** take the manifest's
`ipc:` prefix. Use macOS `"$TMPDIR/discord-ipc-*"`, the Windows TOML literal
string `'\\.\pipe\discord-ipc-*'`, or the matching Flatpak, Snap, or nested
Discord pattern from the approval prompt without its `ipc:` prefix. See
[Install the plugin](../README.md#install-the-plugin) for the platform table
and nested-layout example.

Cliamp reads `allowed_ipc` only at startup. Fully quit and restart Cliamp after
editing `config.toml`; `cliamp plugins reload` does not reload the allowlist.

### 4. Restart and verify

Quit Cliamp completely, start it again, and play a track. The first successful
publish shows `Broadcasting to Discord: Artist - Track` (with the album in
parentheses when present) in Cliamp's status line. Verify from the plugin:

```sh
cliamp plugins call discord-rpc status
cliamp plugins call discord-rpc check
```

`check` should report `status ok`, `snapshot ok`, and `result ok`. If you need
the plugin log, run `cliamp plugins logs discord-rpc`. For general failures,
see the README's [troubleshooting section](../README.md#troubleshooting).

### 5. Remove the old daemon

Stop and remove the old daemon only after the plugin is publishing without it.
The historical `v2.2.0` installer and uninstaller remain available for cleanup;
you can also remove it manually:

**Linux (systemd user unit):**

```sh
systemctl --user disable --now cliamp-rpcd.service
rm -f ~/.config/systemd/user/cliamp-rpcd.service
systemctl --user daemon-reload
rm -f ~/.local/bin/cliamp-rpcd
```

**macOS (launchd agent):**

```sh
launchctl bootout "gui/$(id -u)/com.fazaimron27.cliamp-rpcd" || true
rm -f ~/Library/LaunchAgents/cliamp-rpcd.plist
rm -f ~/.local/share/cliamp-rpcd/cliamp-rpcd.plist
rm -f ~/.local/bin/cliamp-rpcd
```

**Windows (logon Scheduled Task), from PowerShell:**

```powershell
Stop-ScheduledTask -TaskName cliamp-rpcd -ErrorAction SilentlyContinue
Unregister-ScheduledTask -TaskName cliamp-rpcd -Confirm:$false -ErrorAction SilentlyContinue
Remove-Item -LiteralPath (Join-Path $HOME '.local\bin\cliamp-rpcd.exe') -Force -ErrorAction SilentlyContinue
```

If you used custom install directories with the old `uninstall.sh` or
`uninstall.ps1`, run the matching `v2.2.0` uninstaller with those same
`--bin-dir` and `--service-dir` (or `-BinDir`/`-ServiceDir`) options. The old
uninstaller removes the daemon and service while leaving Cliamp plugins,
configuration, and playback state alone. Delete the legacy
`[plugins.discord-rpc]` keys from `config.toml` if they are still present.

## Symptom to fix

| Symptom | Cause | Fix |
| --- | --- | --- |
| Cliamp rejects the manifest with `unknown or duplicate permission` or `ipc permission needs a pattern` | Cliamp predates `v3.1.0` and its plugin local IPC support | Upgrade Cliamp to `v3.1.0` or newer, or use the historical `v2.2.0` line on that host |
| `ipc allowlist required` in `last error` or the plugin log | Missing or mismatched `[plugins] allowed_ipc` entry | Add the platform path pattern above (without `ipc:`), then fully restart Cliamp; `plugins reload` is not enough |
| `unknown host method "ipc.connect"` or `ipc:<pattern> permission required` | The running Cliamp lacks the host service or the plugin's approval is missing or stale | Upgrade Cliamp, run `cliamp plugins trust discord-rpc`, and restart Cliamp |
| `connect to Discord: ...` in the plugin log | Discord is not running, is signed out, or uses a different user session or endpoint | Start the Discord desktop client, check that its socket or named pipe exists, and keep the plugin running so it reconnects |
| Discord shows nothing while `check` reports `result ok` | Discord started after Cliamp, or the card is hidden | The plugin reconnects on its own; press `Alt+D` if presence is hidden and `Alt+S` to inspect the diagnostics screen |
| `cliamp-rpcd: command not found` or a script still calls it | The daemon was removed | Update the plugin through `cliamp plugins update discord-rpc` and remove the old service using the cleanup steps above |
| Activity disappears on pause or stop | Expected behavior | 3.0 clears the card when playback is not playing, matching the 2.2 behavior |

## Staying on 2.2 deliberately

If a machine must keep Cliamp older than `v3.1.0`, use the historical `v2.2.0`
release line and its `cliamp-rpcd` daemon-based installation. Tags and release
artifacts are not rewritten by 3.0. That line is unsupported for new installs on
Cliamp `v3.1.0` or newer and receives no further updates.

There is no rollback command after upgrading to 3.0: the plugin ID is the same,
but the removed daemon is not reinstalled automatically. To return to the old
pairing, reinstall the `v2.2.0` daemon and plugin by hand from that tag.
