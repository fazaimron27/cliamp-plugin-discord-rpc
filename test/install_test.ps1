# Exercises install.ps1 and uninstall.ps1 against a staging directory and a
# temporary bin directory, with a stub Cliamp on PATH and a real logon task.
#
# Every outside program is replaced: the stub Cliamp records its argv, which is
# the transcript these assertions read, and the staged daemon is the real
# binary, so the preflight gate under test is the gate a release archive ships.
# The task itself is registered for real, because the commands that register it
# are the behavior; each case removes it before the next one starts.

#Requires -Version 7.4

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$root = Split-Path -Parent $PSScriptRoot
$work = Join-Path ([System.IO.Path]::GetTempPath()) ('cliamp-install-test.' + [System.Guid]::NewGuid().ToString('N'))
$calls = Join-Path $work 'calls.txt'
$stubDir = Join-Path $work 'bin'
$stage = Join-Path $work 'stage'

function Fail {
  param([string]$Message)
  Write-Host "install_test.ps1: $Message" -ForegroundColor Red
  exit 1
}

function Remove-TestTask {
  $task = Get-ScheduledTask -TaskName 'cliamp-rpcd' -ErrorAction SilentlyContinue
  if (-not $task) {
    return
  }
  if ($task.State -eq 'Running') {
    Stop-ScheduledTask -TaskName 'cliamp-rpcd' -ErrorAction SilentlyContinue
  }
  Unregister-ScheduledTask -TaskName 'cliamp-rpcd' -Confirm:$false
}

function Cleanup {
  Remove-TestTask
  Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}

function New-Prefix {
  param([string]$Name)
  $dir = Join-Path $work "prefix-$Name"
  New-Item -ItemType Directory -Force -Path $dir | Out-Null
  return $dir
}

function Run-Process {
  param([string]$File, [string[]]$Arguments)
  $previous = $ErrorActionPreference
  $ErrorActionPreference = 'Continue'
  try {
    $output = & $File @Arguments 2>&1 | Out-String
    $code = $LASTEXITCODE
  } finally {
    $ErrorActionPreference = $previous
  }
  return @{ Output = $output; Code = $code }
}

function Invoke-PowerShellScript {
  param([string]$Script, [string[]]$Arguments)
  return Run-Process -File 'pwsh' -Arguments (@('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $Script) + $Arguments)
}

function Install-Staged {
  param([string[]]$Arguments)
  return Invoke-PowerShellScript -Script (Join-Path $stage 'install.ps1') -Arguments $Arguments
}

function Install-StagedWithEnvironment {
  param([hashtable]$Environment, [string[]]$Arguments)
  $assignments = ($Environment.GetEnumerator() | ForEach-Object {
      "`$env:$($_.Key) = '$($_.Value.Replace("'", "''"))'"
    }) -join '; '
  $quoted = ($Arguments | ForEach-Object { "'$($_.Replace("'", "''"))'" }) -join ' '
  $wrapper = Join-Path $work 'install-with-environment.ps1'
  @(
    'Set-StrictMode -Version Latest'
    '$global:LASTEXITCODE = 0'
    "$assignments; & '$(Join-Path $stage 'install.ps1')' $quoted"
    'exit $global:LASTEXITCODE'
  ) | Set-Content -LiteralPath $wrapper
  return Run-Process -File 'pwsh' -Arguments @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $wrapper)
}

function Uninstall-Staged {
  param([string[]]$Arguments)
  return Invoke-PowerShellScript -Script (Join-Path $stage 'uninstall.ps1') -Arguments $Arguments
}

function Install-StagedWithEmptyStdin {
  param([string[]]$Arguments)
  $empty = Join-Path $work 'empty.txt'
  $outputFile = Join-Path $work 'stdout.txt'
  $errorFile = Join-Path $work 'stderr.txt'
  Set-Content -LiteralPath $empty -Value ''
  $arguments = @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', (Join-Path $stage 'install.ps1')) + $Arguments
  $process = Start-Process -FilePath 'pwsh' `
    -ArgumentList $arguments `
    -RedirectStandardInput $empty `
    -RedirectStandardOutput $outputFile `
    -RedirectStandardError $errorFile `
    -PassThru `
    -Wait
  $output = (Get-Content -LiteralPath $outputFile -Raw) + (Get-Content -LiteralPath $errorFile -Raw)
  return @{ Output = $output; Code = $process.ExitCode }
}

function Assert-Code {
  param([hashtable]$Result, [string]$Case)
  if ($Result.Code -ne 0) {
    Fail "$Case failed with exit code $($Result.Code):`n$($Result.Output)"
  }
}

function Assert-Failed {
  param([hashtable]$Result, [string]$Case)
  if ($Result.Code -eq 0) {
    Fail "$Case was reported as a success:`n$($Result.Output)"
  }
}

function Get-Calls {
  if (-not (Test-Path -LiteralPath $calls)) {
    return ''
  }
  return (Get-Content -LiteralPath $calls -Raw)
}

function Assert-TaskMissing {
  if (Get-ScheduledTask -TaskName 'cliamp-rpcd' -ErrorAction SilentlyContinue) {
    Fail 'the cliamp-rpcd task still exists'
  }
}

# Start-ScheduledTask returns before the state changes, so a start that reported
# success is only confirmed by watching the task for a moment. The daemon runs
# until it is stopped, so Running is the steady state here.
function Assert-TaskRunning {
  param([string]$Case)
  $deadline = (Get-Date).AddSeconds(10)
  do {
    $task = Get-ScheduledTask -TaskName 'cliamp-rpcd' -ErrorAction SilentlyContinue
    if ($task -and $task.State -eq 'Running') {
      return
    }
    Start-Sleep -Milliseconds 250
  } while ((Get-Date) -lt $deadline)
  $state = if ($task) { $task.State } else { 'missing' }
  Fail "$Case left the task $state, want Running"
}

try {
  New-Item -ItemType Directory -Force -Path $work, $stubDir, $stage | Out-Null
  Remove-TestTask

  & go -C $root build -o (Join-Path $stage 'cliamp-rpcd.exe') ./daemon/cmd/cliamp-rpcd
  if ($LASTEXITCODE -ne 0) { Fail 'the staged daemon did not build' }
  Copy-Item -LiteralPath (Join-Path $root 'install.ps1') -Destination $stage
  Copy-Item -LiteralPath (Join-Path $root 'uninstall.ps1') -Destination $stage
  'test wasm' | Set-Content -LiteralPath (Join-Path $stage 'discord-rpc.wasm')

  $stubSource = Join-Path $stubDir 'main.go'
  @'
package main

import (
	"fmt"
	"os"
	"strings"
)

func main() {
	if path := os.Getenv("CALLS"); path != "" {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err == nil {
			fmt.Fprintln(file, strings.Join(append([]string{os.Args[0]}, os.Args[1:]...), " "))
			file.Close()
		}
	}
	if len(os.Args) >= 3 && os.Args[1] == "plugins" && os.Args[2] == "--help" {
		if os.Getenv("STUB_PLAYER_LINE") == "2" {
			fmt.Print("COMMANDS:\n   install      install a plugin\n   remove       remove a plugin\n")
			return
		}
		fmt.Print("COMMANDS:\n   reload       reload approved code for active plugins\n")
		return
	}
	if len(os.Args) >= 3 && os.Args[1] == "plugins" && os.Args[2] == "install" {
		if os.Getenv("STUB_INSTALL_FAIL") == "1" {
			fmt.Fprintln(os.Stderr, "approval required")
			os.Exit(1)
		}
		fmt.Println("plugin installed")
		return
	}
}
'@ | Set-Content -LiteralPath $stubSource
  & go -C $stubDir build -o cliamp.exe main.go
  if ($LASTEXITCODE -ne 0) { Fail 'the stub Cliamp did not build' }
  $env:PATH = "$stubDir;$env:PATH"
  $env:CALLS = $calls
  $env:STUB_PLAYER_LINE = ''
  $env:STUB_INSTALL_FAIL = ''

  $prefix = New-Prefix 'default'
  $result = Install-Staged @('--bin-dir', $prefix)
  Assert-Code $result 'the default install'
  if (-not (Test-Path -LiteralPath (Join-Path $prefix 'cliamp-rpcd.exe'))) {
    Fail 'the default install did not write the executable'
  }
  $task = Get-ScheduledTask -TaskName 'cliamp-rpcd'
  if (-not $task) {
    Fail 'the default install did not register the task'
  }
  if (-not $task.Settings.Enabled) {
    Fail 'the default install disabled the task itself, so it cannot be started'
  }
  if (-not $task.Triggers -or $task.Triggers.Count -eq 0) {
    Fail 'the default install did not register a logon trigger'
  }
  if ($task.Triggers[0].Enabled) {
    Fail 'the default install left the logon trigger enabled'
  }
  if ((Get-Calls) -match 'plugins install') {
    Fail "the default install installed the plugin:`n$(Get-Calls)"
  }
  if (-not $task.Actions -or $task.Actions.Count -eq 0) {
    Fail 'the registered task has no action'
  }
  $action = $task.Actions[0]
  if ($action.Execute -ne (Join-Path $prefix 'cliamp-rpcd.exe')) {
    Fail "the task runs $($action.Execute), want the installed executable"
  }
  if ($action.Arguments -notmatch '^--log-file ') {
    Fail "the task does not pass --log-file: $($action.Arguments)"
  }
  if (-not $action.Arguments.Contains((Join-Path $prefix 'cliamp-rpcd.log'))) {
    Fail "the task does not write the log it was installed with: $($action.Arguments)"
  }
  if ($result.Output -notmatch 'Start-ScheduledTask -TaskName cliamp-rpcd') {
    Fail "the default install did not print the command it did not run:`n$($result.Output)"
  }

  # The machine architecture is read from the process environment, so each case
  # sets it in the child that runs the installer, after that child has started:
  # Windows recomputes PROCESSOR_ARCHITECTURE when a process starts, so a value
  # passed in from here would not survive. IA64 is unknown, bare x86 is a 32-bit
  # machine, and x86 with a WOW64 value is a 32-bit shell on a 64-bit machine.
  Remove-TestTask
  $prefix = New-Prefix 'architecture'
  $result = Install-StagedWithEnvironment -Environment @{ PROCESSOR_ARCHITECTURE = 'IA64'; PROCESSOR_ARCHITEW6432 = '' } -Arguments @('--bin-dir', $prefix)
  Assert-Failed $result 'an unsupported machine architecture'
  if ($result.Output -notmatch 'unsupported architecture: IA64') {
    Fail "an unsupported machine architecture was not named:`n$($result.Output)"
  }
  $result = Install-StagedWithEnvironment -Environment @{ PROCESSOR_ARCHITECTURE = 'x86'; PROCESSOR_ARCHITEW6432 = 'AMD64' } -Arguments @('--bin-dir', $prefix)
  Assert-Code $result 'a 32-bit PowerShell on a 64-bit machine'

  Set-Content -LiteralPath $calls -Value ''
  Remove-TestTask
  $prefix = New-Prefix 'pwsh-style'
  $result = Install-Staged @('-BinDir', $prefix)
  Assert-Code $result 'the PowerShell-style -BinDir flag'
  if (-not (Test-Path -LiteralPath (Join-Path $prefix 'cliamp-rpcd.exe'))) {
    Fail 'the PowerShell-style install did not write the executable'
  }

  # A relative --bin-dir is resolved against the caller's directory before the
  # task is registered. Task Scheduler does not run an action whose path is
  # relative, so the registered path and the log have to be absolute.
  Remove-TestTask
  Push-Location -LiteralPath $work
  try {
    $result = Install-Staged @('--bin-dir', 'relative')
  } finally {
    Pop-Location
  }
  Assert-Code $result 'a relative --bin-dir'
  $relativePrefix = Join-Path $work 'relative'
  if (-not (Test-Path -LiteralPath (Join-Path $relativePrefix 'cliamp-rpcd.exe'))) {
    Fail 'a relative --bin-dir did not install under the current directory'
  }
  $relativeAction = (Get-ScheduledTask -TaskName 'cliamp-rpcd').Actions[0]
  if ($relativeAction.Execute -ne (Join-Path $relativePrefix 'cliamp-rpcd.exe')) {
    Fail "a relative --bin-dir registered $($relativeAction.Execute), want an absolute path"
  }
  if ($relativeAction.Arguments -notmatch [regex]::Escape((Join-Path $relativePrefix 'cliamp-rpcd.log'))) {
    Fail "a relative --bin-dir registered a relative log: $($relativeAction.Arguments)"
  }

  Set-Content -LiteralPath $calls -Value ''
  Remove-TestTask
  $prefix = New-Prefix 'plugin'
  $result = Install-Staged @('--bin-dir', $prefix, '--with-plugin', '--yes')
  Assert-Code $result 'the plugin install'
  $recorded = Get-Calls
  if ($recorded -notmatch [regex]::Escape("plugins install $stage\discord-rpc.wasm --yes")) {
    Fail "--with-plugin did not install the staged wasm through the resolved player:`n$recorded"
  }
  if ($recorded -notmatch 'plugins remove discord-rpc') {
    Fail "--with-plugin did not clear the old copy first:`n$recorded"
  }
  if ($recorded -notmatch 'plugins reload discord-rpc') {
    Fail "--with-plugin did not ask the player to load the new copy:`n$recorded"
  }

  # A real player prints to stdout and reports a refusal through its exit code.
  # The installer must read the code without mistaking that text for its own
  # result, and must say which command to finish with.
  Set-Content -LiteralPath $calls -Value ''
  Remove-TestTask
  $prefix = New-Prefix 'plugin-fail'
  $env:STUB_INSTALL_FAIL = '1'
  $result = Install-Staged @('--bin-dir', $prefix, '--with-plugin', '--yes')
  $env:STUB_INSTALL_FAIL = ''
  Assert-Failed $result 'a refused plugin install'
  if ($result.Output -notmatch 'the plugin was not installed') {
    Fail "a refused plugin install did not name the command to finish with:`n$($result.Output)"
  }

  # A release archive unpacks into a directory named for it, and the version
  # in that name is the release being installed, not the pinned default the
  # script carries.
  Remove-TestTask
  $archive = Join-Path $work 'cliamp-plugin-discord-rpc_v9.9.9_windows_amd64'
  New-Item -ItemType Directory -Force -Path $archive | Out-Null
  Copy-Item -Path (Join-Path $stage '*') -Destination $archive
  $prefix = New-Prefix 'archive-name'
  $result = Invoke-PowerShellScript -Script (Join-Path $archive 'install.ps1') -Arguments @('--bin-dir', $prefix)
  Assert-Code $result 'an install from an archive-named directory'
  if ($result.Output -notmatch 'Installed cliamp-rpcd v9\.9\.9') {
    Fail "an archive-named directory did not report its own version:`n$($result.Output)"
  }
  if ($result.Output -notmatch 'plugins install .*@v9\.9\.9') {
    Fail "the plugin hint named a version other than the archive's:`n$($result.Output)"
  }

  Set-Content -LiteralPath $calls -Value ''
  Remove-TestTask
  $prefix = New-Prefix 'notty'
  $result = Install-StagedWithEmptyStdin @('--bin-dir', $prefix, '--with-plugin')
  Assert-Failed $result '--with-plugin without --yes on a non-terminal stdin'
  if (Test-Path -LiteralPath (Join-Path $prefix 'cliamp-rpcd.exe')) {
    Fail 'a refused --with-plugin still wrote the executable'
  }
  Assert-TaskMissing

  Remove-TestTask
  $prefix = New-Prefix 'abort'
  'old binary' | Set-Content -LiteralPath (Join-Path $prefix 'cliamp-rpcd.exe')
  $env:STUB_PLAYER_LINE = '2'
  $result = Install-Staged @('--bin-dir', $prefix)
  $env:STUB_PLAYER_LINE = ''
  Assert-Failed $result 'a Cliamp 2.x player'
  if ((Get-Content -LiteralPath (Join-Path $prefix 'cliamp-rpcd.exe') -Raw).Trim() -ne 'old binary') {
    Fail 'a refused preflight replaced the executable before aborting'
  }
  Assert-TaskMissing

  Remove-TestTask
  $prefix = New-Prefix 'noplayer'
  $savedPath = $env:PATH
  $env:PATH = ($savedPath -split ';' | Where-Object { $_ -and $_ -ne $stubDir }) -join ';'
  $result = Install-Staged @('--bin-dir', $prefix, '--with-plugin', '--yes')
  $env:PATH = $savedPath
  Assert-Failed $result '--with-plugin without a Cliamp player'

  Remove-TestTask
  $prefix = New-Prefix 'start'
  $result = Install-Staged @('--bin-dir', $prefix, '--start')
  Assert-Code $result '--start'
  if ($result.Output -notmatch 'Started the cliamp-rpcd task for this session') {
    Fail "--start did not start the task:`n$($result.Output)"
  }
  $task = Get-ScheduledTask -TaskName 'cliamp-rpcd'
  if (-not $task.Settings.Enabled) {
    Fail '--start left the task itself disabled'
  }
  if ($task.Triggers[0].Enabled) {
    Fail '--start also enabled the logon trigger'
  }
  Assert-TaskRunning '--start'

  # Task Scheduler refuses a second instance of a task that is already running
  # (IgnoreNew, SCHED_E_ALREADY_RUNNING), so --enable over a session started by
  # --start must count the existing instance as started instead of failing.
  $result = Install-Staged @('--bin-dir', $prefix, '--enable')
  Assert-Code $result '--enable over a running task'
  if ($result.Output -notmatch 'Started and enabled the cliamp-rpcd task') {
    Fail "--enable over a running task did not report it started:`n$($result.Output)"
  }
  $task = Get-ScheduledTask -TaskName 'cliamp-rpcd'
  if (-not $task.Triggers[0].Enabled) {
    Fail '--enable over a running task did not enable the logon trigger'
  }
  Assert-TaskRunning '--enable over a running task'

  # A second reinstall while the task still runs the pre-copy image is the
  # case the live runbook hit. The first reinstall moved that image to .old and
  # could not delete it, so this one cannot move another copy onto the locked
  # .old. The destination is not in use, so it has to be replaced in place.
  $result = Install-Staged @('--bin-dir', $prefix)
  Assert-Code $result 'a second reinstall while the task is running'
  if ($result.Output -notmatch 'still enabled') {
    Fail "a second reinstall did not say the trigger stayed enabled:`n$($result.Output)"
  }
  Assert-TaskRunning 'a second reinstall while the task is running'

  Remove-TestTask
  $prefix = New-Prefix 'enable'
  $result = Install-Staged @('--bin-dir', $prefix, '--enable')
  Assert-Code $result '--enable'
  $task = Get-ScheduledTask -TaskName 'cliamp-rpcd'
  if (-not $task) {
    Fail '--enable did not leave a registered task'
  }
  if (-not $task.Settings.Enabled) {
    Fail '--enable left the task itself disabled'
  }
  if (-not $task.Triggers[0].Enabled) {
    Fail '--enable did not enable the logon trigger'
  }
  Assert-TaskRunning '--enable'

  # --upgrade runs this same script while the task may be enabled, so a
  # reinstall must not quietly disable a task the user turned on at logon.
  Remove-TestTask
  $prefix = New-Prefix 'preserve'
  $result = Install-Staged @('--bin-dir', $prefix, '--enable')
  Assert-Code $result 'the preserve fixture install'
  $result = Install-Staged @('--bin-dir', $prefix)
  Assert-Code $result 'the reinstall over an enabled task'
  $task = Get-ScheduledTask -TaskName 'cliamp-rpcd'
  if (-not $task.Settings.Enabled) {
    Fail 'a reinstall disabled the task itself'
  }
  if (-not $task.Triggers[0].Enabled) {
    Fail 'a reinstall disabled a logon trigger the user had enabled'
  }
  if ($result.Output -notmatch 'still enabled') {
    Fail "a reinstall of an enabled task did not say so:`n$($result.Output)"
  }

  Remove-TestTask
  $prefix = New-Prefix 'uninstall'
  $result = Install-Staged @('--bin-dir', $prefix)
  Assert-Code $result 'the uninstall fixture install'
  $result = Uninstall-Staged @('--bin-dir', $prefix)
  Assert-Code $result 'uninstall'
  if (Test-Path -LiteralPath (Join-Path $prefix 'cliamp-rpcd.exe')) {
    Fail 'uninstall left the executable behind'
  }
  Assert-TaskMissing

  Write-Host 'install_test.ps1: ok'
  exit 0
} catch {
  Fail $_.Exception.Message
} finally {
  Cleanup
}
