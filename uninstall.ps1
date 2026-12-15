# Removes what install.ps1 put down: the logon Scheduled Task and the daemon
# executable, from the same directory install.ps1 defaults to and overridable
# the same way.
#
# The task is stopped and removed first, so nothing is left running a binary
# that is about to disappear, and nothing else is touched: the Cliamp plugin,
# the configuration, the log file, and the playback state belong to the user and
# are not this script's to remove.

#Requires -Version 7.4

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$defaultBinDir = Join-Path $env:LOCALAPPDATA 'Programs\cliamp-rpc'
$taskName = 'cliamp-rpcd'
$binDir = if ($env:CLIAMP_RPC_BIN_DIR) { $env:CLIAMP_RPC_BIN_DIR } else { $defaultBinDir }
$binDirExplicit = [bool]($env:CLIAMP_RPC_BIN_DIR)

function Show-Usage {
  @"
Usage: uninstall.ps1 [options]

Remove the Cliamp Discord RPC daemon and logon Scheduled Task.
Requires PowerShell 7.4 or later (pwsh).

Options:
  --bin-dir DIRECTORY     Daemon installation directory
                          (default: %LOCALAPPDATA%\Programs\cliamp-rpc)
  -h, --help              Show this help

The CLIAMP_RPC_BIN_DIR environment variable provides the same setting as the
--bin-dir option.

The Cliamp plugin, configuration, log file, and playback state are not removed.
"@
}

function Fail {
  param([string]$Message)
  [Console]::Error.WriteLine("uninstall.ps1: $Message")
  exit 1
}

function Remove-Task {
  $task = Get-ScheduledTask -TaskName $script:taskName -ErrorAction SilentlyContinue
  if (-not $task) {
    return
  }
  if ($task.State -eq 'Running') {
    Stop-ScheduledTask -TaskName $script:taskName -ErrorAction SilentlyContinue
  }
  Unregister-ScheduledTask -TaskName $script:taskName -Confirm:$false
}

function Remove-FromUserPath {
  param([string]$Directory)
  $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
  if (-not $userPath) {
    return
  }
  $kept = @()
  foreach ($part in $userPath -split ';') {
    if ($part -and $part.TrimEnd('\') -ne $Directory.TrimEnd('\')) {
      $kept += $part
    }
  }
  $newPath = $kept -join ';'
  if ($newPath -ne $userPath) {
    [Environment]::SetEnvironmentVariable('Path', $newPath, 'User')
  }
}

function Main {
  param([string[]]$CliArgs)
  $index = 0
  while ($index -lt $CliArgs.Count) {
    $option = $CliArgs[$index]
    switch -Regex ($option) {
      '^--?bin-?dir$' {
        if ($index + 1 -ge $CliArgs.Count) { Fail '--bin-dir requires a value' }
        $script:binDir = $CliArgs[$index + 1]
        $script:binDirExplicit = $true
        $index += 2
      }
      '^(-h|-help|--help)$' { Show-Usage; exit 0 }
      default { Fail "unknown option: $option" }
    }
  }
  if (-not $script:binDir) {
    Fail '--bin-dir cannot be empty'
  }
  $script:binDir = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($script:binDir)

  Remove-Task
  $executable = Join-Path $script:binDir 'cliamp-rpcd.exe'
  $backup = Join-Path $script:binDir '.cliamp-rpcd.exe.old'
  $staged = Join-Path $script:binDir '.cliamp-rpcd.exe.new'
  for ($attempt = 0; $attempt -lt 20; $attempt++) {
    Remove-Item -LiteralPath $executable -Force -ErrorAction SilentlyContinue
    if (-not (Test-Path -LiteralPath $executable)) {
      break
    }
    Start-Sleep -Milliseconds 250
  }
  Remove-Item -LiteralPath $backup -Force -ErrorAction SilentlyContinue
  Remove-Item -LiteralPath $staged -Force -ErrorAction SilentlyContinue
  if (Test-Path -LiteralPath $executable) {
    Fail "could not remove $executable; stop any running cliamp-rpcd process and rerun"
  }
  if (-not $script:binDirExplicit) {
    Remove-FromUserPath -Directory $script:binDir
  }

  Write-Host ''
  Write-Host "Removed $executable"
  Write-Host "Removed the $($script:taskName) logon task"
  Write-Host 'Configuration, log file, and playback state were preserved.'
  Write-Host 'The Cliamp plugin was preserved. To remove it too:'
  Write-Host '  cliamp plugins remove discord-rpc'
}

try {
  Main -CliArgs $args
} catch {
  Fail $_.Exception.Message
}
