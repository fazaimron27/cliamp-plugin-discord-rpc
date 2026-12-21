# Installing on Windows

The daemon can run on Windows 10 1803 or newer and Windows 11. It uses the
same WebAssembly plugin as the Linux install, talks to Cliamp over the same
AF_UNIX socket, and talks to Discord over a named pipe. The difference is the
service model: Windows gets a per-user logon Scheduled Task instead of a
systemd user unit.

These instructions cover the daemon fallback archive. On a Cliamp build with
plugin local IPC support, install only the WebAssembly plugin through Cliamp —
there is no daemon, Scheduled Task, or native executable to install. Older
Cliamp builds that reject the `ipc:` manifest permission should stay on the 2.2
release line and use this fallback daemon path.

This page covers the release archive. For a source checkout, see
[Building from source](building.md).

## Requirements

- Windows 10 1803 or newer, or Windows 11.
- PowerShell 7.4 or newer as `pwsh`. Windows PowerShell 5.1 is refused by
  name; the scripts declare `#Requires -Version 7.4`.
- Cliamp 3 or newer as `cliamp` when you want the plugin installed by the
  installer, on a build that accepts the plugin's manifest permissions. Older
  Cliamp builds reject the `ipc:` permission and need the 2.2 release line. The
  daemon can be installed before the player exists.
- The Discord desktop client, signed in, in the same user session.
- `gh` when the installer downloads the archive itself; it uses
  `gh attestation verify` before unpacking. This is not needed when you
  download the zip yourself.

No administrator rights are required. The Task Scheduler entry belongs to the
current user, runs only while that user is logged on, and has the `Limited`
run level.

## Download and install

Download the Windows zip from the release page:

```powershell
$zip = Join-Path $env:TEMP 'cliamp-rpc.zip'
Invoke-WebRequest `
  -Uri https://github.com/fazaimron27/cliamp-plugin-discord-rpc/releases/download/v2.2.0/cliamp-plugin-discord-rpc_v2.2.0_windows_amd64.zip `
  -OutFile $zip
Expand-Archive -LiteralPath $zip -DestinationPath (Join-Path $env:TEMP 'cliamp-rpc')
cd (Join-Path $env:TEMP 'cliamp-rpc\cliamp-plugin-discord-rpc_v2.2.0_windows_amd64')
```

The zip contains `cliamp-rpcd.exe`, `discord-rpc.wasm`, `install.ps1`,
`uninstall.ps1`, and `README.md`, all in one directory named after the archive.
Keep that directory together: `install.ps1` looks for the executable beside
itself and, when it finds it, installs from the unpacked archive instead of
downloading anything.

Review the installer the same way you would on Linux:

```powershell
Get-Content .\install.ps1
```

Then install. A bare run writes the executable and the task and starts
nothing:

```powershell
.\install.ps1
```

The default directory is `%LOCALAPPDATA%\Programs\cliamp-rpc`, and it is added
to the user `PATH`. A `--bin-dir` install is left out of `PATH`; run it by full
path or add the directory yourself.

### Verify the download

If you downloaded the zip yourself, the installer treats it as local input and
does not verify it. Check the release's `checksums.txt`, or verify the GitHub
Actions provenance:

```powershell
gh attestation verify .\cliamp-plugin-discord-rpc_v2.2.0_windows_amd64.zip `
  --repo fazaimron27/cliamp-plugin-discord-rpc
```

When `install.ps1` downloads the archive itself, it does both checks before
unpacking.

## Flags

| Flag | Effect |
| --- | --- |
| `--with-plugin` | Installs `discord-rpc.wasm` from the same archive through Cliamp 3. Cliamp prints the declared permissions and asks for approval. |
| `--start` | Starts the task for this session. The logon trigger stays disabled. |
| `--enable` | Enables the logon trigger and starts the task. Not implied by `--start`. |
| `--yes` | Approves the plugin trust without prompting. Required with `--with-plugin` when stdin is not a terminal. |
| `--version VERSION` | Installs a named release instead of the current one. |
| `--bin-dir DIRECTORY` | Installs somewhere other than the default. |

A bare install prints the commands it did not run, including
`Start-ScheduledTask` and the `--with-plugin` hint, so nothing starts by
surprise.

`--start` and `--enable` are separate on purpose. The task object is enabled
when it is registered, but its logon trigger is not. That means
`Start-ScheduledTask` works for a single session without turning on the logon
start, while `--enable` flips the trigger and starts the task. Reinstalling,
which is what `--upgrade` does, preserves the trigger state the user chose.

## The task and its log file

The task runs `cliamp-rpcd.exe --log-file <bin-dir>\cliamp-rpcd.log` with the
working directory set to the installation directory. A Task Scheduler process
has no terminal, so the log file is where its lines go:

```powershell
Get-Content -LiteralPath (Join-Path $env:LOCALAPPDATA 'Programs\cliamp-rpc\cliamp-rpcd.log') -Tail 30
```

The task is per user, interactive, and limited. It can read `%APPDATA%` and
open the Discord pipe because it runs inside your session. It does not run at
boot and does not see another user's Discord client.

Useful commands:

```powershell
Get-ScheduledTask -TaskName cliamp-rpcd
Start-ScheduledTask -TaskName cliamp-rpcd
Stop-ScheduledTask -TaskName cliamp-rpcd
Get-ScheduledTaskInfo -TaskName cliamp-rpcd
```

`LastTaskResult 267009` (`0x41301`) means the task is still running; `0` means
it completed. `LastRunTime 11/30/1999` means it has never run.

## Install the plugin

If you did not pass `--with-plugin`, install the plugin on its own:

```powershell
cliamp plugins install fazaimron27/cliamp-plugin-discord-rpc@v2.2.0
```

Cliamp downloads `discord-rpc.wasm`, shows its SHA-256 and permissions, and
asks for approval. On a Cliamp build with local IPC support the prompt also
prints a high-risk warning with every exact `ipc:<pattern>` grant; approve it to
enable the daemonless path, and expect fresh approval if a later release changes
those patterns.

The manifest approval is only the first check. Add the matching user allowlist
entry under `[plugins]` in `config.toml` and restart Cliamp:

```toml
[plugins]
allowed_ipc = ['\\.\pipe\discord-ipc-*']
```

The single-quoted TOML literal string keeps the backslashes unchanged.
`cliamp plugins reload` does not reload the allowlist. A second install reports
that the plugin already exists; remove it first with
`cliamp plugins remove discord-rpc` to reinstall.

## Keep it running

The daemon itself performs both update halves:

```powershell
cliamp-rpcd --check            # Cliamp, plugin, config, and Discord
cliamp-rpcd --update           # the plugin only
cliamp-rpcd --upgrade          # the daemon only
cliamp-rpcd --upgrade --update # both, the daemon first
```

`--upgrade` fetches the release's `install.ps1`, runs it with `pwsh`, and then
restarts the logon task. It needs `pwsh` on `PATH` and `gh` for the download
verification. An archive installed by `--upgrade` keeps the `--bin-dir` and
trigger state of the running install.

## Uninstall

Run the archive's uninstaller. The installed directory does not keep a copy,
so download and extract the archive again if you no longer have it, then:

```powershell
.\uninstall.ps1
```

With a custom directory:

```powershell
.\uninstall.ps1 --bin-dir D:\Tools\cliamp-rpc
```

The uninstaller stops and removes the task and the executable, and preserves
the plugin, the configuration, the log file, and playback state. To remove the
plugin as well:

```powershell
cliamp plugins remove discord-rpc
```

The uninstaller prints the removal lines even when a file was already gone,
which matches `uninstall.sh`.

## SmartScreen and policy

The executable and the scripts are not code-signed, so a clean machine may
show "Windows protected your PC". Use **More info** and **Run anyway** only
after verifying the archive against `checksums.txt` or the attestation above.
A signing certificate would remove the warning; until then, the checksum and
the provenance are the evidence.

`-ExecutionPolicy Bypass` can be blocked by an enterprise policy. In that
case, ask the administrator to allow the pinned script or the `pwsh` host; the
installer itself does not change machine policy.

## Troubleshooting

- **The script refuses to run under Windows PowerShell.** That is the
  `#Requires -Version 7.4` line working as intended. Install PowerShell 7 and
  run the commands in a `pwsh` window.
- **`Start-ScheduledTask` says the task is disabled.** A build before the
  trigger split disabled the whole task; the current installer disables only
  the logon trigger. Reinstall from the current release.
- **The task is `Ready` at logon.** Check
  `(Get-ScheduledTask cliamp-rpcd).Triggers | Format-List Enabled`. A false
  trigger means the install is session-only; rerun `install.ps1 --enable`.
- **`--with-plugin` finds no Cliamp.** Start Cliamp 3 first, or install the
  plugin later with `cliamp plugins install`.
- **Discord activity does not appear.** Confirm Discord is running in the same
  session and is not elevated when the daemon is not. A Discord running as
  administrator has a pipe the non-elevated daemon cannot open.
- **The daemon cannot find Cliamp.** Cliamp's socket defaults to
  `%APPDATA%\cliamp\cliamp.sock`. If you set `CLIAMP_CONFIG_DIR`, the daemon
  needs the same value; the Windows AF_UNIX path limit is about 107 bytes.
