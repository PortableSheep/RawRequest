# Tests the update of an install made by the Windows setup program, on a real
# Windows machine: installs an old version into Program Files, then has the
# updater helper apply a newer setup program the way the app does.
#
# It installs and removes RawRequest and edits the system PATH, so it only
# runs in CI, or with -Force on a machine you do not mind it doing that to.
# Needs Go, NSIS (makensis) and an administrator PowerShell.
param([switch]$Force)

$ErrorActionPreference = 'Stop'
if (-not $env:CI -and -not $Force) {
  throw 'This installs and removes RawRequest in Program Files. Pass -Force to run it outside CI.'
}

$root = Split-Path -Parent $PSScriptRoot
$work = Join-Path ([IO.Path]::GetTempPath()) "rr-installer-test-$PID"
$inst = Join-Path $env:ProgramFiles 'RawRequest'
$desktopLink = Join-Path ([Environment]::GetFolderPath('Desktop')) 'RawRequest.lnk'
$makensis = 'C:\Program Files (x86)\NSIS\makensis.exe'
$envKey = 'SYSTEM\CurrentControlSet\Control\Session Manager\Environment'

function Check($ok, $what) {
  if ($ok) { Write-Host "ok     $what" } else { throw "FAILED $what" }
}
function Native($what) {
  if ($LASTEXITCODE -ne 0) { throw "$what failed with exit code $LASTEXITCODE" }
}
function InstalledVersion {
  foreach ($key in 'HKLM:\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\RawRequest',
                   'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\RawRequest') {
    if (Test-Path $key) { return (Get-ItemProperty $key).DisplayVersion }
  }
  return $null
}
function UninstallKeyPath {
  foreach ($key in 'HKLM:\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\RawRequest',
                   'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\RawRequest') {
    if (Test-Path $key) { return $key }
  }
  throw 'RawRequest is not registered as installed'
}
# Read without expanding %names%, so writing it back changes nothing else.
function SystemPath {
  $key = [Microsoft.Win32.Registry]::LocalMachine.OpenSubKey($envKey)
  try { return [string]$key.GetValue('Path', '', 'DoNotExpandEnvironmentNames') } finally { $key.Close() }
}
function OnSystemPath { return (SystemPath).Split(';') -contains $inst }

if (Test-Path $inst) { throw "$inst already exists; this test will not touch an existing install" }
New-Item -ItemType Directory -Force $work, "$work\run" | Out-Null

try {
  Push-Location $root

  Write-Host '== Build the helper and two versions of the setup program'
  go build -o "$work\updater.exe" ./cmd/rawrequest-updater; Native 'building the updater'
  foreach ($version in '0.0.1', '0.0.2') {
    $stage = "$work\stage-$version"
    New-Item -ItemType Directory -Force $stage | Out-Null
    go build -ldflags "-X main.version=$version" -o "$stage\RawRequest.exe" ./e2e/cmd/stubapp; Native 'building the stand-in app'
    Copy-Item "$work\updater.exe" "$stage\rawrequest-updater.exe"
    & $makensis /V2 "/DVERSION=$version" "/DSTAGING_DIR=$stage" "/DOUT_DIR=$work" 'build\windows\installer.nsi'; Native 'makensis'
  }

  Write-Host '== Install the old version'
  $setup = Start-Process "$work\RawRequest-0.0.1-windows-setup.exe" -ArgumentList '/S' -Wait -PassThru
  Check ($setup.ExitCode -eq 0) 'the setup program installs without windows'
  Check (Test-Path "$inst\RawRequest.exe") 'the app is in Program Files'
  Check (Test-Path "$inst\uninstall.exe") 'the uninstaller is there (this is how the app knows it was installed by the setup program)'
  Check (Test-Path "$inst\rawrequest-updater.exe") 'the updater helper is there'
  Check ((InstalledVersion) -eq '0.0.1') 'Windows lists version 0.0.1'
  Check (OnSystemPath) 'a first install adds the folder to PATH'
  Check (Test-Path $desktopLink) 'a first install creates the desktop shortcut'

  Write-Host '== Undo the choices a person may have made differently'
  $key = [Microsoft.Win32.Registry]::LocalMachine.OpenSubKey($envKey, $true)
  try {
    $kept = (SystemPath).Split(';') | Where-Object { $_ -ne $inst }
    $key.SetValue('Path', ($kept -join ';'), 'ExpandString')
  } finally { $key.Close() }
  Remove-ItemProperty -Path (UninstallKeyPath) -Name 'AddedToPath'
  Remove-Item $desktopLink
  Check (-not (OnSystemPath)) 'the folder is off PATH again'

  Write-Host '== A setup program that fails its checksum is never run'
  $bad = "$work\run\bad-setup.exe"
  Copy-Item "$work\RawRequest-0.0.2-windows-setup.exe" $bad
  & "$work\updater.exe" --install-path $inst --installer-path $bad --sha256 ('0' * 64) --relaunch=false
  Check ($LASTEXITCODE -ne 0) 'the helper reports the failure'
  Check ((InstalledVersion) -eq '0.0.1') 'the installed version is unchanged'
  Check (-not (Test-Path $bad)) 'the bad download is deleted'

  Write-Host '== An update does not claim success while a copy of the app is still running'
  $env:RR_STUB_SLEEP = '25'
  $second = Start-Process "$inst\RawRequest.exe" -PassThru   # a copy the updater does not know about
  $env:RR_STUB_SLEEP = '0'
  Start-Sleep -Seconds 1
  $blocked = "$work\run\blocked-setup.exe"
  Copy-Item "$work\RawRequest-0.0.2-windows-setup.exe" $blocked
  & "$work\updater.exe" --install-path $inst --installer-path $blocked --sha256 (Get-FileHash $blocked -Algorithm SHA256).Hash --relaunch=false
  Check ($LASTEXITCODE -ne 0) 'the helper reports that the files could not be replaced'
  Check ((InstalledVersion) -eq '0.0.1') 'Windows still lists version 0.0.1'
  Check (Test-Path $blocked) 'the download is kept for another try'
  Stop-Process -Id $second.Id -Force
  $second.WaitForExit()

  Write-Host '== Update the way the app does'
  $env:RR_STUB_SLEEP = '6'
  $app = Start-Process "$inst\RawRequest.exe" -PassThru   # the "running app"
  $env:RR_STUB_SLEEP = '0'
  $marker = "$work\relaunched.txt"
  $env:RR_STUB_MARKER = $marker
  # The app runs a copy of the helper, because the setup program replaces the original.
  $helper = "$work\run\rawrequest-updater-run.exe"
  Copy-Item "$inst\rawrequest-updater.exe" $helper
  $download = "$work\run\rawrequest-update-artifact-1.exe"
  Copy-Item "$work\RawRequest-0.0.2-windows-setup.exe" $download
  $sum = (Get-FileHash $download -Algorithm SHA256).Hash.ToLower()

  & $helper --pid $app.Id --install-path $inst --installer-path $download --sha256 $sum --relaunch=true
  Check ($LASTEXITCODE -eq 0) 'the helper finishes without an error'
  Check ($app.HasExited) 'it waited for the running app to close first'
  Check ((InstalledVersion) -eq '0.0.2') 'Windows lists version 0.0.2'
  Check (Test-Path "$inst\uninstall.exe") 'the uninstaller is still there'
  Check (Test-Path "$inst\rawrequest.exe") 'the command-line copy is still there'
  for ($i = 0; $i -lt 40 -and -not (Test-Path $marker); $i++) { Start-Sleep -Milliseconds 250 }
  Check (Test-Path $marker) 'the app was started again'
  Check ((Get-Content $marker -Raw) -eq '0.0.2') 'and it is the new version that started'
  Check (-not (Test-Path $download)) 'the downloaded setup program is removed'
  Check (-not (OnSystemPath)) 'PATH was left as the person had it'
  Check (-not (Test-Path $desktopLink)) 'the removed desktop shortcut was not put back'

  Write-Host ''
  Write-Host 'All checks passed.'
}
finally {
  Pop-Location
  $env:RR_STUB_MARKER = $null
  $env:RR_STUB_SLEEP = $null
  if (Test-Path "$inst\uninstall.exe") {
    # "_?=" makes the uninstaller run in place, so it can be waited for.
    Start-Process "$inst\uninstall.exe" -ArgumentList '/S', "_?=$inst" -Wait
    Remove-Item -Recurse -Force $inst -ErrorAction SilentlyContinue
  }
  Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
}
