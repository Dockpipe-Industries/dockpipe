$ErrorActionPreference = "Stop"
$releaseRoot = $env:DOCKPIPE_RELEASE_ROOT
if (-not $releaseRoot) {
  $releaseRoot = Join-Path $PWD "bin"
}
$version = $env:DOCKPIPE_ADAPTER_0
if (-not $version) {
  throw "DOCKPIPE_ADAPTER_0 must specify the MSI release version"
}

$smokeArgs = @{
  MsiPath = Join-Path $releaseRoot "msi-dist/dockpipe_${version}_windows_amd64.msi"
  ExpectLauncher = $true
  ExpectDesktopInput = [bool]$env:DOCKPIPE_WINDOWS_DESKTOP_INPUT_STAGE
}
$smoke = Join-Path $PSScriptRoot "smoke-test.ps1"
& $smoke @smokeArgs

if ($env:DOCKPIPE_WINDOWS_BOOT_WORKER_QUALIFICATION -ceq '1') {
  $bootWorkerMsi = Join-Path $releaseRoot "boot-worker-msi/dockpipe-boot-worker_${version}_windows_amd64.msi"
  & $smoke -MsiPath $bootWorkerMsi -ExpectBootWorker
}
