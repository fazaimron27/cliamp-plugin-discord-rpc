# Installs from an unpacked Windows release archive and removes it again. The
# archive is the file users download, so this checks the zip's layout, the
# installer's beside-the-archive branch, and the uninstaller, none of which the
# source-checkout installer test covers.
#
# The version is read from the archive name, and -Version, when given, has to
# agree with it: the release job passes the tag, so a misnamed archive fails
# before publish.

#Requires -Version 7.4

param(
  [Parameter(Mandatory)][string]$Archive,
  [string]$Version
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$taskName = 'cliamp-rpcd'

function Fail {
  param([string]$Message)
  Write-Host "archive_test.ps1: $Message" -ForegroundColor Red
  exit 1
}

function Invoke-Script {
  param([string]$Path, [string[]]$Arguments)
  $previous = $ErrorActionPreference
  $ErrorActionPreference = 'Continue'
  try {
    $output = & pwsh -NoProfile -ExecutionPolicy Bypass -File $Path @Arguments 2>&1 | Out-String
    $code = $LASTEXITCODE
  } finally {
    $ErrorActionPreference = $previous
  }
  return @{ Output = $output; Code = $code }
}

function Remove-TestTask {
  $task = Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue
  if (-not $task) {
    return
  }
  if ($task.State -eq 'Running') {
    Stop-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue
  }
  Unregister-ScheduledTask -TaskName $taskName -Confirm:$false
}

$work = Join-Path ([System.IO.Path]::GetTempPath()) ('cliamp-archive.' + [guid]::NewGuid().ToString('N'))
try {
  $leaf = Split-Path -Leaf $Archive
  if ($leaf -notmatch '^cliamp-plugin-discord-rpc_(v[0-9]+\.[0-9]+\.[0-9]+)_windows_amd64\.zip$') {
    Fail "unexpected archive name: $leaf"
  }
  $tag = $Matches[1]
  if ($Version -and $Version -ne $tag) {
    Fail "archive is named $tag, want $Version"
  }

  New-Item -ItemType Directory -Force -Path $work | Out-Null
  Expand-Archive -LiteralPath $Archive -DestinationPath $work
  $directory = Join-Path $work ([System.IO.Path]::GetFileNameWithoutExtension($leaf))
  foreach ($file in @('cliamp-rpcd.exe', 'discord-rpc.wasm', 'install.ps1', 'uninstall.ps1', 'README.md')) {
    if (-not (Test-Path -LiteralPath (Join-Path $directory $file))) {
      Fail "the archive is missing $file"
    }
  }

  $bin = Join-Path $work 'bin'
  $result = Invoke-Script -Path (Join-Path $directory 'install.ps1') -Arguments @('--bin-dir', $bin)
  if ($result.Code -ne 0) {
    Fail "install.ps1 failed with exit code $($result.Code):`n$($result.Output)"
  }
  $reported = (& (Join-Path $bin 'cliamp-rpcd.exe') --version | Out-String).Trim()
  if ("v$reported" -ne $tag) {
    Fail "the installed binary reports $reported, want $tag"
  }
  if (-not (Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue)) {
    Fail 'install.ps1 did not register the task'
  }

  $result = Invoke-Script -Path (Join-Path $directory 'uninstall.ps1') -Arguments @('--bin-dir', $bin)
  if ($result.Code -ne 0) {
    Fail "uninstall.ps1 failed with exit code $($result.Code):`n$($result.Output)"
  }
  if (Test-Path -LiteralPath (Join-Path $bin 'cliamp-rpcd.exe')) {
    Fail 'uninstall.ps1 left the executable behind'
  }
  if (Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue) {
    Fail 'uninstall.ps1 left the task registered'
  }

  Write-Host 'archive_test.ps1: ok'
} catch {
  Fail $_.Exception.Message
} finally {
  Remove-TestTask
  Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
