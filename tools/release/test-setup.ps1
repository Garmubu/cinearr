# Tries the Windows installer (run by release.yml before the release is
# published): a new installation, an update over each previous installer,
# the return to it, and the removal. The player is started for real.
#
#   test-setup.ps1 -Setup Cinearr-Setup-X.exe [-Previous a.exe, b.exe] [-Shots folder]
param([Parameter(Mandatory)][string]$Setup, [string[]]$Previous = @(), [string]$Shots = '')
$ErrorActionPreference = 'Stop'
$dir = Join-Path $env:TEMP 'Cinéarr é test'   # accents, as in many user names
$player = Join-Path $dir 'player\cinearr-player.exe'

function Run($exe, [string[]]$arguments) {
  $p = Start-Process -FilePath (Resolve-Path $exe) -ArgumentList $arguments -PassThru
  $null = $p.Handle # keeps the exit code
  if (-not $p.WaitForExit(300000)) { throw "$exe did not end" }
  if ($p.ExitCode -ne 0) { throw "$exe ended with $($p.ExitCode)" }
}
function Install($exe, [switch]$Update) {
  $a = @('/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', "/DIR=`"$dir`"")
  if ($Update) { $a += '/UPDATE' }
  Run $exe $a
  Start-Sleep 3
  Get-Process cinearr -ErrorAction SilentlyContinue | Stop-Process -Force # started again after an update
}
function Uninstall {
  Run (Join-Path $dir 'unins000.exe') @('/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', '/DELETEDATA=no')
  Start-Sleep 5 # its copy removes the last files
  if (Test-Path $dir) { throw "left after the removal: $((Get-ChildItem $dir -Recurse).FullName -join ', ')" }
}
function Check([bool]$ok, [string]$what) { if ($ok) { "ok    $what" } else { throw "FAILED  $what" } }
function Files { (Get-ChildItem (Join-Path $dir 'player') -Recurse -File).Count }

$source = (Get-ChildItem dist\windows-installer\player -Recurse -File).Count
Install $Setup
Check (Test-Path $player) 'new installation: the player is there'
Check ((Files) -eq $source) "new installation: $source files"
$env:CINEARR_TEST_PLAYER = $player
$env:CINEARR_TEST_SHOTS = if ($Shots) { New-Item -ItemType Directory -Force $Shots | Out-Null; (Resolve-Path $Shots).Path } else { '' }
go test -count=1 -v -run TestInstalledPlayer ./internal/player ./internal/app
if ($LASTEXITCODE) { throw 'the installed player does not work' }
Check ((Files) -eq $source) 'the player wrote nothing in its folder'
Uninstall
Check $true 'removal: nothing left'
foreach ($old in $Previous) {
  $name = Split-Path $old -Leaf
  Install $old
  Set-Content (New-Item -Force (Join-Path $dir 'player\config\old-file.lua')) 'x'
  Install $Setup -Update
  Check ((Files) -eq $source) "update over ${name}: $source files, none of an older player"
  Install $old -Update
  Check (Test-Path (Join-Path $dir 'cinearr.exe')) "back to ${name}: installed"
  Uninstall
  Check $true "back to $name, then removal: nothing left"
}
