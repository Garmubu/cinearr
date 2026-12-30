# Tries the Windows installer (run by release.yml before the release is
# published): a new installation, an update over each previous installer,
# the return to it, and the removal. The window and the player are opened
# for real.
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
}
function Stop-Cinearr { Start-Sleep 3; Get-Process cinearr -ErrorAction SilentlyContinue | Stop-Process -Force }
function Uninstall {
  Run (Join-Path $dir 'unins000.exe') @('/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', '/DELETEDATA=no')
  Start-Sleep 5 # its copy removes the last files
  if (Test-Path $dir) { throw "left after the removal: $((Get-ChildItem $dir -Recurse).FullName -join ', ')" }
}
# the process of Cinearr whose window is open and drawn by WebView2
function Window {
  for ($i = 0; $i -lt 120; $i++) {
    $p = Get-Process cinearr -ErrorAction SilentlyContinue | Where-Object MainWindowTitle -eq 'Cinearr' | Select-Object -First 1
    if ($p -and (Engines $p.Id)) { return $p }
    Start-Sleep -Milliseconds 250
  }
}
# one Cinearr only, once those started meanwhile are gone
function Alone {
  for ($i = 0; $i -lt 120; $i++) {
    if (@(Get-Process cinearr -ErrorAction SilentlyContinue).Count -eq 1) { return $true }
    Start-Sleep -Milliseconds 250
  }
  return $false
}
function Engines($id) { Get-CimInstance Win32_Process -Filter "Name='msedgewebview2.exe' AND ParentProcessId=$id" }
function Check([bool]$ok, [string]$what) { if ($ok) { "ok    $what" } else { throw "FAILED  $what" } }
function Files { (Get-ChildItem (Join-Path $dir 'player') -Recurse -File).Count }

$source = (Get-ChildItem dist\windows-installer\player -Recurse -File).Count
Install $Setup
Check (Test-Path $player) 'new installation: the player is there'
Check ((Files) -eq $source) "new installation: $source files"
Check ((Get-Item (Join-Path $dir 'THIRD-PARTY-LICENSES.txt')).Length -gt 0) 'new installation: the licences are there'
Check (Test-Path (Join-Path ([Environment]::GetFolderPath('Programs')) 'Cinearr.lnk')) 'new installation: the shortcut that the notifications need is there'
$env:CINEARR_TEST_PLAYER = $player
$env:CINEARR_TEST_SHOTS = if ($Shots) { New-Item -ItemType Directory -Force $Shots | Out-Null; (Resolve-Path $Shots).Path } else { '' }
go test -count=1 -v -run TestInstalledPlayer ./internal/player ./internal/app
if ($LASTEXITCODE) { throw 'the installed player does not work' }
Check ((Files) -eq $source) 'the player wrote nothing in its folder'
1..3 | ForEach-Object { Start-Process (Join-Path $dir 'cinearr.exe') }
$first = Window
Check ($null -ne $first) 'the window opens'
Check (Alone) 'three clicks: one Cinearr'
Install $Setup -Update
$second = Window
Check ($first.HasExited -and $second -and $second.Id -ne $first.Id) 'update: the window is closed, then opened again'
Check (Alone) 'update: one Cinearr'
Uninstall
Check ($second.HasExited -and -not (Window)) 'removal: the window is closed, nothing left'
foreach ($old in $Previous) {
  $name = Split-Path $old -Leaf
  Install $old
  Start-Process (Join-Path $dir 'cinearr.exe')
  $before = Window
  Set-Content (New-Item -Force (Join-Path $dir 'player\config\old-file.lua')) 'x'
  Install $Setup -Update
  Check ((Files) -eq $source) "update over ${name}: $source files, none of an older player"
  Check ($null -ne (Window)) "update over ${name}: the window opens"
  Check ((Alone) -and (-not $before -or $before.HasExited)) "update over ${name}: one Cinearr"
  Install $old -Update
  Stop-Cinearr
  Check (Test-Path (Join-Path $dir 'cinearr.exe')) "back to ${name}: installed"
  Uninstall
  Check $true "back to $name, then removal: nothing left"
}
