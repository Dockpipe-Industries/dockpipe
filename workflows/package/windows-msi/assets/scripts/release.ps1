$ErrorActionPreference = "Stop"
$releaseRoot = $env:DOCKPIPE_RELEASE_ROOT
if (-not $releaseRoot) {
  $releaseRoot = Join-Path $PWD "bin"
}
$ProgressPreference = 'SilentlyContinue'

$launcherStage = Join-Path $releaseRoot "desktop-stage"
foreach ($required in @("dockpipe-launcher.exe", "Qt6Core.dll", "platforms/qwindows.dll")) {
  if (-not (Test-Path -LiteralPath (Join-Path $launcherStage $required) -PathType Leaf)) {
    throw "Desktop MSI requires the deployed launcher runtime: $required"
  }
}

$buildArgs = @{
  Version = $env:DOCKPIPE_ADAPTER_0
  SourceExe = Join-Path $PWD "src/bin/dockpipe.exe"
  LauncherStageDir = $launcherStage
  OutDir = Join-Path $releaseRoot "msi-dist"
}
if ($env:DOCKPIPE_WINDOWS_DESKTOP_INPUT_STAGE) {
  $inputStage = (Resolve-Path -LiteralPath $env:DOCKPIPE_WINDOWS_DESKTOP_INPUT_STAGE).Path
  $inputFiles = @{
    SourceExe = "dockpipe.exe"
    WorkerHost = "dockpipe-worker.exe"
    DesktopInputService = "dockpipe-desktop-input-service.exe"
    DesktopInputHelper = "dockpipe-desktop-input-helper.exe"
    DesktopInputNotices = "THIRD-PARTY-NOTICES.txt"
  }
  foreach ($parameter in $inputFiles.Keys) {
    $path = Join-Path $inputStage $inputFiles[$parameter]
    if (-not (Test-Path -LiteralPath $path -PathType Leaf)) {
      throw "Desktop input MSI requires the staged file: $path"
    }
    $buildArgs[$parameter] = $path
  }
}

$zip = Join-Path $env:TEMP "wix314.zip"
Invoke-WebRequest -Uri "https://github.com/wixtoolset/wix3/releases/download/wix3141rtm/wix314-binaries.zip" -OutFile $zip
$expectedWixSHA256 = "6ac824e1642d6f7277d0ed7ea09411a508f6116ba6fae0aa5f2c7daa2ff43d31"
if ((Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash -ine $expectedWixSHA256) {
  throw "WiX 3.14.1 archive did not match the expected SHA-256."
}

$dest = Join-Path $env:RUNNER_TEMP "wix314-expand"
if (Test-Path -LiteralPath $dest) { Remove-Item -LiteralPath $dest -Recurse -Force }
New-Item -ItemType Directory -Force -Path $dest | Out-Null
Expand-Archive -LiteralPath $zip -DestinationPath $dest -Force
Remove-Item -LiteralPath $zip -Force
$destFull = (Resolve-Path -LiteralPath $dest).Path.TrimEnd('\')
# wix314-binaries.zip puts candle.exe + light.exe at the extract root (not bin\). build.ps1 supports both layouts.
$rootCandle = Join-Path $destFull "candle.exe"
$binCandle = Join-Path $destFull "bin\candle.exe"
if (-not ((Test-Path -LiteralPath $rootCandle) -or (Test-Path -LiteralPath $binCandle))) {
  throw "candle.exe not found at WiX zip root or under bin\ at $destFull"
}
$buildArgs.WixRoot = $destFull
$build = Join-Path $PSScriptRoot "build.ps1"
& $build @buildArgs

if ($env:DOCKPIPE_WINDOWS_BOOT_WORKER_QUALIFICATION -ceq '1') {
  $bootWorkerArgs = @{
    BootWorker = $true
    Version = $buildArgs.Version
    SourceExe = Join-Path $PWD "src/bin/dockpipe.exe"
    OutDir = Join-Path $releaseRoot "boot-worker-msi"
    WixRoot = $destFull
  }
  & $build @bootWorkerArgs
}
