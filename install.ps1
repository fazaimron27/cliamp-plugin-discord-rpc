# Installs the daemon and its logon Scheduled Task on Windows: the executable
# into %LOCALAPPDATA%\Programs\cliamp-rpc and the task into the current user's
# task folder, both overridable by flag or by environment variable.
#
# It runs from one of two places. Beside an unpacked release archive, where the
# executable and the wasm already sit in the script's own directory, it installs
# what is there. Anywhere else it downloads the zip for the version pinned below
# and verifies that download before use - the GitHub attestation first, then the
# published checksum - so a tampered or truncated archive fails rather than
# being installed.
#
# The task is registered with its logon trigger disabled, and nothing is
# started by default: whether the daemon should run, and whether it should run
# at logon, is the user's decision. --start starts it for this session,
# --enable enables the logon trigger and starts it, and a bare run prints the
# commands it did not run.
#
# --with-plugin installs the WebAssembly plugin from the same archive through
# the Cliamp 3 player --preflight resolves. It is opt-in for the same reason as
# the task: it writes the player's plugin directory and records a trust
# approval.
#
# The staged executable's own --preflight runs before the installed binary is
# replaced. It resolves the player the way --update does and refuses a Cliamp
# 2.x, which cannot load this release, so a refusal leaves the machine
# untouched.
#
# The machine architecture comes from the environment variables Windows defines
# for this process, because Windows PowerShell could resolve
# RuntimeInformation to the incomplete copy PSReadLine loads. A 32-bit shell on
# a 64-bit machine reports x86 there, so the WOW64 variable wins when it is set.
# Windows recomputes PROCESSOR_ARCHITECTURE whenever a process starts, and some
# automation hosts start processes with a reduced environment, so a missing
# value falls back to the runtime's own view of the machine.

#Requires -Version 7.4

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$repository = 'fazaimron27/cliamp-plugin-discord-rpc'
$defaultVersion = 'v2.0.0'
$defaultBinDir = Join-Path $env:LOCALAPPDATA 'Programs\cliamp-rpc'
$taskName = 'cliamp-rpcd'
$scriptDir = $PSScriptRoot
$tempDir = $null

$version = if ($env:CLIAMP_RPC_VERSION) { $env:CLIAMP_RPC_VERSION } else { $defaultVersion }
$binDir = if ($env:CLIAMP_RPC_BIN_DIR) { $env:CLIAMP_RPC_BIN_DIR } else { $defaultBinDir }
$binDirExplicit = [bool]($env:CLIAMP_RPC_BIN_DIR)

$withPlugin = $false
$startTask = $false
$enableTask = $false
$assumeYes = $false

function Show-Usage {
  @"
Usage: install.ps1 [options]

Install the Cliamp Discord RPC daemon and logon Scheduled Task.
Requires PowerShell 7.4 or later (pwsh).

Options:
  --version VERSION       Release version to install (default: v2.0.0)
  --bin-dir DIRECTORY     Daemon installation directory
                          (default: %LOCALAPPDATA%\Programs\cliamp-rpc)
  --with-plugin           Install the Discord RPC plugin through Cliamp 3
  --start                 Start the task now
  --enable                Start the task now and at logon
  --yes                   Approve the plugin trust without prompting
  -h, --help              Show this help

Nothing is started or enabled unless --start or --enable is given. A bare run
writes the executable and task and prints the commands it did not run.

The default directory is added to the user PATH; a --bin-dir is left to you.

--with-plugin needs Cliamp 3. Cliamp prints the plugin's declared permissions
and asks for approval; when stdin is not a terminal, pass --yes.

The CLIAMP_RPC_VERSION and CLIAMP_RPC_BIN_DIR environment variables provide the
same settings as the corresponding options.
"@
}

function Fail {
  param([string]$Message)
  [Console]::Error.WriteLine("install.ps1: $Message")
  exit 1
}

function Write-Step {
  param([string]$Message)
  Write-Host $Message
}

function Resolve-Source {
  param([string]$Directory, [string]$Version, [string]$Architecture)
  $staged = Join-Path $Directory 'cliamp-rpcd.exe'
  if (Test-Path -LiteralPath $staged) {
    return $Directory
  }
  if (-not (Get-Command gh -ErrorAction SilentlyContinue)) {
    Fail 'required command not found: gh'
  }
  $package = "cliamp-plugin-discord-rpc_${Version}_windows_${Architecture}"
  $archive = "${package}.zip"
  $baseUrl = "https://github.com/${script:repository}/releases/download/${Version}"
  $script:tempDir = Join-Path ([System.IO.Path]::GetTempPath()) ("cliamp-rpc-install." + [System.Guid]::NewGuid().ToString('N'))
  New-Item -ItemType Directory -Path $script:tempDir | Out-Null

  Write-Step "Downloading $archive..."
  Invoke-WebRequest -Uri "$baseUrl/$archive" -OutFile (Join-Path $script:tempDir $archive)
  Invoke-WebRequest -Uri "$baseUrl/checksums.txt" -OutFile (Join-Path $script:tempDir 'checksums.txt')

  gh attestation verify (Join-Path $script:tempDir $archive) `
    --repo $script:repository `
    --signer-workflow "$script:repository/.github/workflows/release.yml" `
    --source-ref "refs/tags/$Version" `
    --deny-self-hosted-runners | Out-Null
  if ($LASTEXITCODE -ne 0) {
    Fail "release provenance verification failed for $archive"
  }

  $expected = $null
  foreach ($line in Get-Content -LiteralPath (Join-Path $script:tempDir 'checksums.txt')) {
    $fields = @($line -split '\s+' | Where-Object { $_ })
    if ($fields.Count -eq 2 -and ($fields[1].TrimStart('*') -eq $archive -or $fields[1].TrimStart('*') -eq "./$archive")) {
      $expected = $fields[0]
      break
    }
  }
  if (-not $expected) {
    Fail "checksum not found for $archive"
  }
  $actual = (Get-FileHash -LiteralPath (Join-Path $script:tempDir $archive) -Algorithm SHA256).Hash
  if ($actual -ne $expected.ToUpperInvariant()) {
    Fail "checksum verification failed for $archive"
  }

  Expand-Archive -LiteralPath (Join-Path $script:tempDir $archive) -DestinationPath $script:tempDir -Force
  return Join-Path $script:tempDir $package
}

function Install-Binary {
  param([string]$Source, [string]$Destination)
  $directory = Split-Path -Parent $Destination
  $leaf = Split-Path -Leaf $Destination
  $backup = Join-Path $directory ('.' + $leaf + '.old')
  $staged = Join-Path $directory ('.' + $leaf + '.new')
  if (Test-Path -LiteralPath $backup) {
    Remove-Item -LiteralPath $backup -Force -ErrorAction SilentlyContinue
  }
  if (Test-Path -LiteralPath $staged) {
    Remove-Item -LiteralPath $staged -Force -ErrorAction SilentlyContinue
  }
  if (-not (Test-Path -LiteralPath $Destination)) {
    Copy-Item -LiteralPath $Source -Destination $Destination -Force
    return
  }
  if (Test-Path -LiteralPath $backup) {
    # The previous install moved the running image here and could not delete
    # it, so it is still locked. Nothing runs the destination, which is the
    # copy that install wrote, so replace it through a staged file instead of
    # moving it onto the locked backup. A second reinstall before a restart
    # takes this path.
    Copy-Item -LiteralPath $Source -Destination $staged -Force
    try {
      Move-Item -LiteralPath $staged -Destination $Destination -Force
    } finally {
      Remove-Item -LiteralPath $staged -Force -ErrorAction SilentlyContinue
    }
    return
  }
  Move-Item -LiteralPath $Destination -Destination $backup -Force
  try {
    Copy-Item -LiteralPath $Source -Destination $Destination -Force
  } catch {
    Move-Item -LiteralPath $backup -Destination $Destination -Force
    throw
  }
  if (Test-Path -LiteralPath $backup) {
    Remove-Item -LiteralPath $backup -Force -ErrorAction SilentlyContinue
  }
}

function Try-StartTask {
  try {
    $task = Get-ScheduledTask -TaskName $script:taskName -ErrorAction Stop
    # Task Scheduler refuses a second instance with IgnoreNew, so a task that
    # is already running counts as started rather than as a failure. --enable
    # over a session started by --start takes this path.
    if ($task.State -ne 'Running') {
      Start-ScheduledTask -TaskName $script:taskName -ErrorAction Stop
    }
    return $true
  } catch {
    Write-Step "Could not start the cliamp-rpcd task: $($_.Exception.Message)"
    Write-Step "  Start-ScheduledTask -TaskName $script:taskName"
    return $false
  }
}

function Try-EnableTask {
  try {
    $task = Get-ScheduledTask -TaskName $script:taskName -ErrorAction Stop
    foreach ($trigger in $task.Triggers) {
      $trigger.Enabled = $true
    }
    Set-ScheduledTask -TaskName $script:taskName -Trigger $task.Triggers -ErrorAction Stop | Out-Null
    return $true
  } catch {
    Write-Step "Could not enable the cliamp-rpcd logon trigger: $($_.Exception.Message)"
    Write-Step '  Enable the trigger in Task Scheduler (taskschd.msc).'
    return $false
  }
}

function Register-DaemonTask {
  param([string]$Executable, [string]$LogFile)
  $currentUser = [System.Security.Principal.WindowsIdentity]::GetCurrent().Name
  $existing = Get-ScheduledTask -TaskName $script:taskName -ErrorAction SilentlyContinue
  $wasEnabled = $false
  if ($existing -and $existing.Settings.Enabled) {
    $wasEnabled = $true
    foreach ($existingTrigger in $existing.Triggers) {
      if (-not $existingTrigger.Enabled) {
        $wasEnabled = $false
      }
    }
  }
  $action = New-ScheduledTaskAction -Execute $Executable `
    -Argument ('--log-file "{0}"' -f $LogFile) `
    -WorkingDirectory (Split-Path -Parent $Executable)
  $trigger = New-ScheduledTaskTrigger -AtLogOn -User $currentUser
  if (-not $wasEnabled) {
    $trigger.Enabled = $false
  }
  $principal = New-ScheduledTaskPrincipal -UserId $currentUser -LogonType Interactive -RunLevel Limited
  $settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries `
    -DontStopIfGoingOnBatteries `
    -ExecutionTimeLimit ([TimeSpan]::Zero) `
    -RestartCount 3 `
    -RestartInterval (New-TimeSpan -Minutes 1) `
    -MultipleInstances IgnoreNew
  Register-ScheduledTask -TaskName $script:taskName `
    -Action $action `
    -Trigger $trigger `
    -Principal $principal `
    -Settings $settings `
    -Description 'Cliamp Discord Rich Presence bridge' `
    -Force | Out-Null
  return [bool]$wasEnabled
}

function Add-ToUserPath {
  param([string]$Directory)
  $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
  if (-not $userPath) {
    [Environment]::SetEnvironmentVariable('Path', $Directory, 'User')
    return
  }
  foreach ($part in $userPath -split ';') {
    if ($part.TrimEnd('\') -eq $Directory.TrimEnd('\')) {
      return
    }
  }
  [Environment]::SetEnvironmentVariable('Path', ($userPath.TrimEnd(';') + ';' + $Directory), 'User')
}

function Invoke-Native {
  param([string]$Executable, [string[]]$Arguments, [switch]$Capture)
  $previous = $ErrorActionPreference
  $ErrorActionPreference = 'Continue'
  $text = ''
  try {
    if ($Capture) {
      $text = (& $Executable @Arguments 2>&1 | Out-String)
    } else {
      & $Executable @Arguments | Out-Host
    }
    $code = $LASTEXITCODE
  } finally {
    $ErrorActionPreference = $previous
  }
  return @{ Text = $text; Code = $code }
}

function Preflight-Player {
  param([string]$Executable)
  $help = Invoke-Native -Executable $Executable -Arguments @('--help') -Capture
  if ($help.Text -notmatch '--preflight') {
    return $null
  }
  $result = Invoke-Native -Executable $Executable -Arguments @('--preflight') -Capture
  $output = $result.Text.Trim()
  if ($result.Code -ne 0) {
    [Console]::Error.WriteLine($output)
    Fail 'this release needs Cliamp 3; nothing was installed'
  }
  if ($output -match '^ok: (.+) is a Cliamp 3 player$') {
    return $Matches[1]
  }
  if ($output -match '^ok: no Cliamp is running') {
    return ''
  }
  Fail "unexpected preflight answer: $output"
}

function Install-Plugin {
  param([string]$Player, [string]$Wasm)
  Write-Step ''
  Write-Step "Installing the Discord RPC plugin through $Player"
  Write-Step 'Cliamp prints the declared permissions and asks for approval.'
  $null = Invoke-Native -Executable $Player -Arguments @('plugins', 'remove', 'discord-rpc') -Capture
  $approval = @()
  if ($script:assumeYes) {
    $approval = @('--yes')
  }
  $installed = Invoke-Native -Executable $Player -Arguments (@('plugins', 'install', $Wasm) + $approval)
  if ($installed.Code -ne 0) {
    Fail "the plugin was not installed; finish with: $Player plugins install $Wasm"
  }
  $reloaded = Invoke-Native -Executable $Player -Arguments @('plugins', 'reload', 'discord-rpc') -Capture
  if ($reloaded.Code -ne 0) {
    Write-Step 'If Cliamp is running, restart it to load the plugin.'
  }
}

function Remove-TempDirectory {
  if ($script:tempDir -and (Test-Path -LiteralPath $script:tempDir)) {
    Remove-Item -LiteralPath $script:tempDir -Recurse -Force -ErrorAction SilentlyContinue
  }
}

function Main {
  param([string[]]$CliArgs)
  $index = 0
  while ($index -lt $CliArgs.Count) {
    $option = $CliArgs[$index]
    switch -Regex ($option) {
      '^--?version$' {
        if ($index + 1 -ge $CliArgs.Count) { Fail '--version requires a value' }
        $script:version = $CliArgs[$index + 1]
        $index += 2
      }
      '^--?bin-?dir$' {
        if ($index + 1 -ge $CliArgs.Count) { Fail '--bin-dir requires a value' }
        $script:binDir = $CliArgs[$index + 1]
        $script:binDirExplicit = $true
        $index += 2
      }
      '^--?with-?plugin$' { $script:withPlugin = $true; $index++ }
      '^--?start$' { $script:startTask = $true; $index++ }
      '^--?enable$' { $script:enableTask = $true; $index++ }
      '^--?yes$' { $script:assumeYes = $true; $index++ }
      '^(-h|-help|--help)$' { Show-Usage; exit 0 }
      default { Fail "unknown option: $option" }
    }
  }

  if ($script:withPlugin -and -not $script:assumeYes -and [Console]::IsInputRedirected) {
    Fail "--with-plugin needs --yes when stdin is not a terminal; Cliamp prints the plugin's permissions and asks for approval"
  }
  if ($script:version -notmatch '^v\d+\.\d+\.\d+$') {
    Fail "invalid release version: $($script:version)"
  }
  if (-not $script:binDir) {
    Fail '--bin-dir cannot be empty'
  }
  $script:binDir = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($script:binDir)

  $machine = $env:PROCESSOR_ARCHITECTURE
  if ($machine -eq 'x86' -and $env:PROCESSOR_ARCHITEW6432) {
    $machine = $env:PROCESSOR_ARCHITEW6432
  }
  if (-not $machine) {
    $machine = switch ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()) {
      'X64' { 'AMD64' }
      'Arm64' { 'ARM64' }
      'X86' { 'x86' }
      default { '' }
    }
  }
  $architecture = switch ($machine) {
    'AMD64' { 'amd64' }
    'ARM64' { 'arm64' }
    default { Fail "unsupported architecture: $machine" }
  }

  $sourceDir = Resolve-Source -Directory $script:scriptDir -Version $script:version -Architecture $architecture
  $staged = Join-Path $sourceDir 'cliamp-rpcd.exe'
  if (-not (Test-Path -LiteralPath $staged)) {
    Fail 'cliamp-rpcd.exe is missing from the release'
  }
  $installedVersion = $script:version
  $packageName = Split-Path -Leaf $sourceDir
  if ($packageName -match '^cliamp-plugin-discord-rpc_(v[0-9.]+)_windows_') {
    $installedVersion = $Matches[1]
  }

  $player = Preflight-Player -Executable $staged
  $preflightSupported = $null -ne $player
  if ($script:withPlugin -and -not $player) {
    if (-not $preflightSupported) {
      Fail "release $installedVersion predates --preflight, so --with-plugin cannot resolve the player; install the plugin with: cliamp plugins install $($script:repository)@$installedVersion"
    }
    Fail "no running Cliamp 3 was found; start Cliamp 3, then rerun with --with-plugin (or install the plugin later with: cliamp plugins install $($script:repository)@$installedVersion)"
  }

  New-Item -ItemType Directory -Force -Path $script:binDir | Out-Null
  $destination = Join-Path $script:binDir 'cliamp-rpcd.exe'
  $wasm = Join-Path $sourceDir 'discord-rpc.wasm'
  if ($script:withPlugin -and -not (Test-Path -LiteralPath $wasm)) {
    Fail 'discord-rpc.wasm is missing from the release'
  }
  Install-Binary -Source $staged -Destination $destination
  $logFile = Join-Path $script:binDir 'cliamp-rpcd.log'
  $keptEnabled = Register-DaemonTask -Executable $destination -LogFile $logFile
  if (-not $script:binDirExplicit) {
    Add-ToUserPath -Directory $script:binDir
  }

  if ($script:withPlugin) {
    Install-Plugin -Player $player -Wasm $wasm
  }

  $started = $false
  $enabled = $false
  if ($script:enableTask) {
    $enabled = Try-EnableTask
    $started = Try-StartTask
  } elseif ($script:startTask) {
    $started = Try-StartTask
  }

  Write-Step ''
  Write-Step "Installed cliamp-rpcd $installedVersion"
  Write-Step "  Daemon:   $destination"
  Write-Step "  Log file: $logFile"
  Write-Step "  Task:     $script:taskName"
  if ($enabled -and $started) {
    Write-Step 'Started and enabled the cliamp-rpcd task.'
  } elseif ($enabled) {
    Write-Step 'Enabled the cliamp-rpcd task at logon.'
  } elseif ($started) {
    Write-Step 'Started the cliamp-rpcd task for this session.'
    Write-Step 'To also start it at logon, rerun this script with --enable.'
  } elseif ($keptEnabled) {
    Write-Step 'The logon trigger was enabled before and is still enabled.'
    Write-Step 'To run the new copy now:'
    Write-Step "  Stop-ScheduledTask -TaskName $script:taskName"
    Write-Step "  Start-ScheduledTask -TaskName $script:taskName"
  } else {
    Write-Step 'The logon trigger is disabled and the task is not running.'
    Write-Step 'To start it for this session:'
    Write-Step "  Start-ScheduledTask -TaskName $script:taskName"
    Write-Step 'To start it now and at logon, rerun this script with --enable.'
  }
  if (-not $script:withPlugin) {
    Write-Step ''
    Write-Step 'The Discord RPC plugin was not installed by this run. To install it:'
    Write-Step "  cliamp plugins install $($script:repository)@$installedVersion"
  }
}

try {
  Main -CliArgs $args
} catch {
  Fail $_.Exception.Message
} finally {
  Remove-TempDirectory
}
