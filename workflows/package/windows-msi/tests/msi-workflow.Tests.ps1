# Exercise the release workflow's actual PowerShell calls against the MSI scripts'
# parameter contracts, without downloading WiX or installing an MSI.
$ErrorActionPreference = "Stop"
$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot "../../../..")).Path
$workflowLines = Get-Content -LiteralPath (Join-Path $repoRoot ".github/workflows/release.yml")

function Get-WorkflowScript {
    param([string]$StepName)

    $inStep = $false
    $hasReleaseVersion = $false
    foreach ($line in $workflowLines) {
        if ($line -eq "      - name: $StepName") {
            $inStep = $true
            continue
        }
        if (-not $inStep) { continue }
        if ($line -ceq '          DOCKPIPE_ADAPTER_0: ${{ needs.meta.outputs.version }}') {
            $hasReleaseVersion = $true
        }
        if ($line -match '^        run: python workflows/shared/launch.py (workflows/[^ ]+\.yml)$') {
            if (-not $hasReleaseVersion) {
                throw "Expected $StepName to receive the release version"
            }
            $workflow = Join-Path $repoRoot $Matches[1]
            foreach ($command in Get-Content -LiteralPath $workflow) {
                if ($command -match '^    cmd: pwsh -NoProfile -File (workflows/[^ ]+\.ps1)$') {
                    return Join-Path $repoRoot $Matches[1]
                }
            }
            throw "Expected an owning PowerShell workflow for $StepName"
        }
        if ($line.StartsWith('      - ')) { break }
    }
    throw "Workflow step not found: $StepName"
}

function New-ParameterRecorder {
    param([string]$Source, [string]$Destination)

    $tokens = $null
    $parseErrors = $null
    $ast = [System.Management.Automation.Language.Parser]::ParseFile($Source, [ref]$tokens, [ref]$parseErrors)
    if ($parseErrors.Count -ne 0 -or -not $ast.ParamBlock) {
        throw "Cannot read MSI parameter contract: $Source"
    }
    $body = '$PSBoundParameters | ConvertTo-Json -Compress -Depth 4 | Add-Content -LiteralPath ($PSCommandPath + ".jsonl")'
    Set-Content -LiteralPath $Destination -Value ($ast.ParamBlock.Extent.Text + "`n" + $body)
}

function Assert-Equal {
    param($Actual, $Expected, [string]$Label)

    if ($Actual -cne $Expected) { throw "${Label}: expected '$Expected', got '$Actual'" }
}

function Test-MsiBinaryArchitecture {
    param([string]$Fixture)

    $source = Join-Path $repoRoot "workflows/package/windows-msi/assets/scripts/build.ps1"
    $tokens = $null
    $parseErrors = $null
    $build = [System.Management.Automation.Language.Parser]::ParseFile($source, [ref]$tokens, [ref]$parseErrors)
    if ($parseErrors.Count -ne 0) { throw "Cannot parse MSI packager" }

    $check = $build.Find({
        param($node)
        $node -is [System.Management.Automation.Language.FunctionDefinitionAst] -and
            $node.Name -eq "Assert-MsiBinaryArchitecture"
    }, $true)
    if (-not $check) { throw "MSI PE architecture check is missing" }
    $assertArchitecture = [scriptblock]::Create($check.Body.Extent.Text.TrimStart('{').TrimEnd('}'))
    $binary = Join-Path $Fixture "architecture.exe"
    $bytes = [byte[]]::new(70)
    $bytes[0] = 0x4D
    $bytes[1] = 0x5A
    $bytes[0x3C] = 64
    $bytes[64] = 0x50
    $bytes[65] = 0x45

    foreach ($target in @(
        @{ Name = "amd64"; Machine = [uint16]0x8664; Other = "arm64" },
        @{ Name = "arm64"; Machine = [uint16]0xAA64; Other = "amd64" }
    )) {
        [BitConverter]::GetBytes($target.Machine).CopyTo($bytes, 68)
        [IO.File]::WriteAllBytes($binary, $bytes)
        & $assertArchitecture -Path $binary -Architecture $target.Name

        $rejected = $false
        try { & $assertArchitecture -Path $binary -Architecture $target.Other } catch {
            if (-not $_.Exception.Message.StartsWith("Binary does not match")) { throw }
            $rejected = $true
        }
        Assert-Equal $rejected $true "Reject a mixed-architecture payload"
    }

    $bytes[0x3C] = 255
    [IO.File]::WriteAllBytes($binary, $bytes)
    $rejected = $false
    try { & $assertArchitecture -Path $binary -Architecture "arm64" } catch {
        if (-not $_.Exception.Message.StartsWith("Invalid PE header offset")) { throw }
        $rejected = $true
    }
    Assert-Equal $rejected $true "Reject an out-of-range PE header"
}

function Test-MsiLicenseRendering {
    param([string]$Fixture)

    $source = Join-Path $repoRoot "workflows/package/windows-msi/assets/scripts/build.ps1"
    $tokens = $null
    $parseErrors = $null
    $build = [System.Management.Automation.Language.Parser]::ParseFile($source, [ref]$tokens, [ref]$parseErrors)
    if ($parseErrors.Count -ne 0) { throw "Cannot parse MSI packager" }

    $renderer = $build.Find({
        param($node)
        $node -is [System.Management.Automation.Language.FunctionDefinitionAst] -and
            $node.Name -eq "Write-MsiLicenseRtf"
    }, $true)
    if (-not $renderer) { throw "MSI license renderer is missing" }

    $rtfPath = Join-Path $Fixture "test license.rtf"
    $licensePath = Join-Path $repoRoot "LICENSE"
    $header = '{\rtf1\ansi\deff0{\fonttbl{\f0 Segoe UI;}}\f0\fs20 '
    $render = [scriptblock]::Create($renderer.Body.Extent.Text.TrimStart('{').TrimEnd('}'))
    & $render -Source $licensePath -Destination $rtfPath
    $rtf = [IO.File]::ReadAllText($rtfPath)
    Assert-Equal ($rtf.StartsWith($header) -and $rtf.EndsWith('}')) $true "License RTF envelope"
    $body = $rtf.Substring($header.Length, $rtf.Length - $header.Length - 1)
    $plain = $body.Replace("\par`r`n", "`n").Replace('\{', '{').Replace('\}', '}').Replace('\\', '\')
    $license = [IO.File]::ReadAllText($licensePath) -replace '\r\n|\r', "`n"
    Assert-Equal $plain $license "MSI license preserves the repository license text"

    $fixtureLicense = Join-Path $Fixture "raw license.txt"
    [IO.File]::WriteAllText($fixtureLicense, '{\}' + [char]0x00E9)
    & $render -Source $fixtureLicense -Destination $rtfPath
    Assert-Equal ([IO.File]::ReadAllText($rtfPath)) ($header + '\{\\\}\u233?}') "RTF special characters"
}

function Test-PackageSnapshotComparison {
    $tokens = $null
    $parseErrors = $null
    $source = Join-Path $repoRoot "workflows/package/windows-msi/assets/scripts/smoke-test.ps1"
    $ast = [System.Management.Automation.Language.Parser]::ParseFile($source, [ref]$tokens, [ref]$parseErrors)
    if ($parseErrors.Count -ne 0) { throw "Cannot parse MSI smoke test" }
    $comparisons = @($ast.FindAll({
        param($node)
        if ($node -isnot [System.Management.Automation.Language.IfStatementAst]) { return $false }
        $condition = $node.Clauses[0].Item1.Extent.Text
        return $condition.Contains('$currentPackageSnapshot') -and $condition.Contains('$baselinePackageSnapshot')
    }, $true))
    if ($comparisons.Count -ne 1) { throw "Expected one package snapshot comparison" }
    $comparison = [scriptblock]::Create($comparisons[0].Extent.Text)
    $cases = @(
        @{
            Name = "empty"
            Baseline = @()
            Current = @()
            Reject = $false
        },
        @{
            Name = "unchanged"
            Baseline = @("existing")
            Current = @("existing")
            Reject = $false
        },
        @{
            Name = "unchanged tree"
            Baseline = @("dir", "dir/file")
            Current = @("dir", "dir/file")
            Reject = $false
        },
        @{
            Name = "added"
            Baseline = @()
            Current = @("leftover")
            Reject = $true
        },
        @{
            Name = "removed"
            Baseline = @("existing")
            Current = @()
            Reject = $true
        },
        @{
            Name = "replaced"
            Baseline = @("existing")
            Current = @("different")
            Reject = $true
        }
    )

    foreach ($case in $cases) {
        $baselinePackageSnapshot = $case.Baseline
        $currentPackageSnapshot = $case.Current
        $packageDir = "fixture core directory"
        $rejected = $false
        try {
            & $comparison
        } catch {
            if (-not $_.Exception.Message.StartsWith("Installed dockpipe package contents did not return to baseline")) {
                throw
            }
            $rejected = $true
        }
        Assert-Equal $rejected $case.Reject ("Core snapshot " + $case.Name)
    }
}

function New-FixtureFile {
    param([string]$Path)

    New-Item -ItemType Directory -Force -Path (Split-Path -Parent $Path) | Out-Null
    Set-Content -LiteralPath $Path -Value "fixture"
}

function Assert-FailsWith {
    param([scriptblock]$Action, [string]$Message)

    try {
        & $Action
    } catch {
        if (-not $_.Exception.Message.Contains($Message)) {
            throw
        }
        return
    }
    throw "Expected an error containing '$Message'"
}

function Test-ReleaseEntrypoints {
    param([string]$Fixture)

    $wix = @{ Trusted = $true; Expansions = 0 }
    function Invoke-WebRequest {
        param([string]$Uri, [string]$OutFile)

        New-FixtureFile -Path $OutFile
    }

    function Get-FileHash {
        param([string]$LiteralPath, [string]$Algorithm)

        Assert-Equal $LiteralPath (Join-Path $env:TEMP "wix314.zip") "Verify the downloaded archive"
        Assert-Equal $Algorithm "SHA256" "Verify WiX using SHA-256"
        if ($wix.Trusted) {
            return @{ Hash = "6ac824e1642d6f7277d0ed7ea09411a508f6116ba6fae0aa5f2c7daa2ff43d31" }
        }
        return @{ Hash = "0" * 64 }
    }

    function Expand-Archive {
        param([string]$Path, [string]$DestinationPath, [switch]$Force)

        $wix.Expansions++
        New-FixtureFile -Path (Join-Path $DestinationPath "candle.exe")
    }

    $scripts = Join-Path $Fixture "scripts"
    New-Item -ItemType Directory -Force -Path $scripts | Out-Null
    Copy-Item -LiteralPath (Get-WorkflowScript "Install WiX and build MSI") -Destination $scripts
    Copy-Item -LiteralPath (Get-WorkflowScript "Smoke test MSI install/uninstall") -Destination $scripts
    $release = Join-Path $scripts "release.ps1"
    $smokeRelease = Join-Path $scripts "smoke-release.ps1"
    $buildRecorder = Join-Path $scripts "build.ps1"
    $smokeRecorder = Join-Path $scripts "smoke-test.ps1"
    $source = Join-Path $repoRoot "workflows/package/windows-msi/assets/scripts"
    New-ParameterRecorder -Source (Join-Path $source "build.ps1") -Destination $buildRecorder
    New-ParameterRecorder -Source (Join-Path $source "smoke-test.ps1") -Destination $smokeRecorder

    $unsignedCli = Join-Path $Fixture "src/bin/dockpipe.exe"
    $signedStage = Join-Path $Fixture "signed input stage"
    $signedCli = Join-Path $signedStage "dockpipe.exe"
    $launcherStage = Join-Path $Fixture "bin/desktop-stage"
    $outputDir = Join-Path $Fixture "bin/msi-dist"
    $bootWorkerOutputDir = Join-Path $Fixture "bin/boot-worker-msi"
    $env:DOCKPIPE_ADAPTER_0 = "0.6.0"
    $env:DOCKPIPE_WINDOWS_DESKTOP_INPUT_STAGE = $null
    $env:DOCKPIPE_WINDOWS_BOOT_WORKER_QUALIFICATION = $null
    $env:RUNNER_TEMP = Join-Path $Fixture "runner temp"
    $env:TEMP = $env:RUNNER_TEMP

    Push-Location $Fixture
    try {
        New-FixtureFile -Path $unsignedCli
        Assert-FailsWith -Action { & $release } -Message "Desktop MSI requires the deployed launcher runtime"
        foreach ($required in @("dockpipe-launcher.exe", "Qt6Core.dll", "platforms/qwindows.dll")) {
            New-FixtureFile -Path (Join-Path $launcherStage $required)
        }

        $wix.Trusted = $false
        Assert-FailsWith -Action { & $release } -Message "WiX 3.14.1 archive did not match the expected SHA-256."
        Assert-Equal $wix.Expansions 0 "Reject a mismatched archive before expanding it"
        Assert-Equal (Test-Path -LiteralPath ($buildRecorder + ".jsonl")) $false "Do not build after a WiX verification failure"
        $wix.Trusted = $true

        $signedPayload = @{
            WorkerHost = "dockpipe-worker.exe"
            DesktopInputService = "dockpipe-desktop-input-service.exe"
            DesktopInputHelper = "dockpipe-desktop-input-helper.exe"
            DesktopInputNotices = "THIRD-PARTY-NOTICES.txt"
        }
        foreach ($name in $signedPayload.Values) {
            New-FixtureFile -Path (Join-Path $signedStage $name)
        }

        $msiPath = Join-Path $outputDir "dockpipe_0.6.0_windows_amd64.msi"
        $bootWorkerMsi = Join-Path $bootWorkerOutputDir "dockpipe-boot-worker_0.6.0_windows_amd64.msi"
        New-FixtureFile -Path $msiPath
        New-FixtureFile -Path (Join-Path $outputDir "dockpipe_0.5.0_windows_amd64.msi")
        New-FixtureFile -Path $bootWorkerMsi
        New-FixtureFile -Path (Join-Path $bootWorkerOutputDir "dockpipe-boot-worker_0.5.0_windows_amd64.msi")
        foreach ($nonOptIn in @($null, '0')) {
            $env:DOCKPIPE_WINDOWS_BOOT_WORKER_QUALIFICATION = $nonOptIn

            & $release
            $builds = @(Get-Content -LiteralPath ($buildRecorder + ".jsonl") | ForEach-Object { $_ | ConvertFrom-Json })
            Remove-Item -LiteralPath ($buildRecorder + ".jsonl")
            Assert-Equal $builds.Count 1 "Build only the regular MSI without boot-worker qualification"
            Assert-Equal $builds[0].OutDir $outputDir "Keep the regular MSI output path"

            & $smokeRelease
            $smokes = @(Get-Content -LiteralPath ($smokeRecorder + ".jsonl") | ForEach-Object { $_ | ConvertFrom-Json })
            Remove-Item -LiteralPath ($smokeRecorder + ".jsonl")
            Assert-Equal $smokes.Count 1 "Smoke only the regular MSI even if a boot-worker MSI already exists"
            Assert-Equal $smokes[0].MsiPath $msiPath "Keep the regular release MSI smoke"
        }

        $env:DOCKPIPE_WINDOWS_BOOT_WORKER_QUALIFICATION = '1'
        foreach ($machine in @($false, $true)) {
            if ($machine) {
                $env:DOCKPIPE_WINDOWS_DESKTOP_INPUT_STAGE = $signedStage
                Assert-FailsWith -Action { & $release } -Message "Desktop input MSI requires the staged file: $signedCli"
                New-FixtureFile -Path $signedCli
            }

            & $release
            $builds = @(Get-Content -LiteralPath ($buildRecorder + ".jsonl") | ForEach-Object { $_ | ConvertFrom-Json })
            Remove-Item -LiteralPath ($buildRecorder + ".jsonl")
            Assert-Equal $builds.Count 2 "Build the desktop and boot-worker MSIs"
            $build = $builds[0]
            Assert-Equal $build.Version "0.6.0" "Version"
            Assert-Equal $build.OutDir $outputDir "OutDir"
            Assert-Equal $build.WixRoot (Join-Path $env:RUNNER_TEMP "wix314-expand") "WixRoot"
            Assert-Equal $build.LauncherStageDir $launcherStage "LauncherStageDir"
            Assert-Equal ($build.PSObject.Properties.Name -contains "PackageStoreDir") $false "Standalone MSI has no package store input"
            if ($machine) {
                Assert-Equal $build.SourceExe $signedCli "Machine-wide SourceExe"
                foreach ($parameter in $signedPayload.Keys) {
                    Assert-Equal $build.$parameter (Join-Path $signedStage $signedPayload[$parameter]) $parameter
                }
            } else {
                Assert-Equal $build.SourceExe $unsignedCli "Per-user SourceExe"
                Assert-Equal ($build.PSObject.Properties.Name -contains "DesktopInputService") $false "Per-user MSI omits the service"
            }

            $boot = $builds[1]
            Assert-Equal $boot.BootWorker.IsPresent $true "Build the dedicated boot worker"
            Assert-Equal $boot.Version $build.Version "Use the same release version"
            Assert-Equal $boot.WixRoot $build.WixRoot "Use the same verified WiX tools"
            Assert-Equal $boot.OutDir $bootWorkerOutputDir "Keep the boot-worker candidate in its own output directory"
            Assert-Equal $boot.SourceExe $unsignedCli "Use the release CLI for the boot worker"
            Assert-Equal (($boot.PSObject.Properties.Name | Sort-Object) -join ',') 'BootWorker,OutDir,SourceExe,Version,WixRoot' "Package only the boot-worker inputs"

            & $smokeRelease
            $smokes = @(Get-Content -LiteralPath ($smokeRecorder + ".jsonl") | ForEach-Object { $_ | ConvertFrom-Json })
            Remove-Item -LiteralPath ($smokeRecorder + ".jsonl")
            Assert-Equal $smokes.Count 2 "Smoke both MSI products"
            $smoke = $smokes[0]
            Assert-Equal $smoke.MsiPath $msiPath "Select the version being released"
            Assert-Equal $smoke.ExpectLauncher.IsPresent $true "ExpectLauncher"
            Assert-Equal $smoke.ExpectDesktopInput.IsPresent $machine "ExpectDesktopInput"
            $bootSmoke = $smokes[1]
            Assert-Equal $bootSmoke.MsiPath $bootWorkerMsi "Smoke the boot-worker candidate from this release"
            Assert-Equal $bootSmoke.ExpectBootWorker.IsPresent $true "Use the boot-worker smoke checks"
            Assert-Equal (($bootSmoke.PSObject.Properties.Name | Sort-Object) -join ',') 'ExpectBootWorker,MsiPath' "Smoke only the boot-worker installation contract"
        }

        Add-Content -LiteralPath $smokeRecorder -Value @'
if ($ExpectBootWorker) { throw 'Installed boot-worker CLI does not advertise remote worker-service --state.' }
'@
        Assert-FailsWith -Action { & $smokeRelease } -Message 'Installed boot-worker CLI does not advertise remote worker-service --state.'
    } finally {
        Pop-Location
    }
}

function Test-SmokeCleanupAndScope {
    param([string]$Fixture, [bool]$Machine, [switch]$InstallFails)

    $env:LOCALAPPDATA = Join-Path $Fixture "Local AppData"
    $env:APPDATA = Join-Path $Fixture "Roaming AppData"
    $env:ProgramW6432 = Join-Path $Fixture "Program Files"
    $env:ProgramData = Join-Path $Fixture "ProgramData"
    $env:TEMP = $Fixture

    $fixtureInstallRoot = $env:LOCALAPPDATA
    $fixtureStartMenuRoot = $env:APPDATA
    $fixtureScope = "User"
    if ($Machine) {
        $fixtureInstallRoot = $env:ProgramW6432
        $fixtureStartMenuRoot = $env:ProgramData
        $fixtureScope = "Machine"
    }

    $fixtureInstall = Join-Path $fixtureInstallRoot "dockpipe"
    $fixtureWorker = Join-Path $fixtureInstall "dockpipe-worker.exe"
    $fixturePayload = @(
        Join-Path $fixtureInstall "dockpipe.exe"
        Join-Path $fixtureInstall "dockpipe-launcher.exe"
        Join-Path $fixtureInstall "dockpipe-terminal-host.exe"
        Join-Path $fixtureInstall "Qt6Core.dll"
        Join-Path $fixtureInstall "platforms/qwindows.dll"
        Join-Path $fixtureStartMenuRoot "Microsoft/Windows/Start Menu/Programs/Dockpipe/Dockpipe.lnk"
        $fixtureWorker
    )
    if ($Machine) {
        $fixtureInput = Join-Path $fixtureInstallRoot "Dockpipe Desktop Input"
        $fixturePayload += @(
            Join-Path $fixtureInput "dockpipe.exe"
            Join-Path $fixtureInput "dockpipe-desktop-input-service.exe"
            Join-Path $fixtureInput "dockpipe-desktop-input-helper.exe"
            Join-Path $fixtureInput "THIRD-PARTY-NOTICES.txt"
        )
    }

    $fixtureState = @{ Actions = [Collections.Generic.List[string]]::new(); ServiceInstalled = $false; ServiceChecks = 0 }
    function Get-CimInstance {
        param([string]$ClassName, [string]$Filter)

        Assert-Equal $ClassName "Win32_Service" "Query service registration"
        Assert-Equal $Filter "Name = 'DockpipeDesktopInput'" "Query only the Dockpipe service"
        $fixtureState.ServiceChecks++
        if ($fixtureState.ServiceInstalled) {
            return @{ StartMode = "Auto"; StartName = "LocalSystem" }
        }
    }

    function Start-Process {
        param([string]$FilePath, [string[]]$ArgumentList, [switch]$Wait, [switch]$PassThru)

        Assert-Equal $FilePath "msiexec.exe" "Run Windows Installer"
        Assert-Equal $pathScope $fixtureScope "Check the expected scoped PATH"
        $action = $ArgumentList[0]
        $fixtureState.Actions.Add($action)

        if ($action -eq "/i") {
            if ($InstallFails) {
                return @{ ExitCode = 1603 }
            }

            foreach ($path in $fixturePayload) {
                New-FixtureFile -Path $path
            }
            $workerBytes = [byte[]]::new(158)
            $workerBytes[0x3c] = 64
            $workerBytes[64] = 0x50
            $workerBytes[65] = 0x45
            $workerBytes[156] = 2
            [IO.File]::WriteAllBytes($fixtureWorker, $workerBytes)
            $fixtureState.ServiceInstalled = $Machine
        } elseif ($action -eq "/x") {
            if ($InstallFails) {
                return @{ ExitCode = 1605 }
            }

            foreach ($path in $fixturePayload) {
                Remove-Item -LiteralPath $path
            }
            $fixtureState.ServiceInstalled = $false
        }
        return @{ ExitCode = 0 }
    }

    function python {
        throw "Fixture failure after validating the installed payload"
    }

    $msi = Join-Path $Fixture "test.msi"
    New-FixtureFile -Path $msi
    $smoke = Join-Path $repoRoot "workflows/package/windows-msi/assets/scripts/smoke-test.ps1"
    $expectedFailure = if ($InstallFails) {
        "MSI install failed with exit code 1603"
    } else {
        "Fixture failure after validating the installed payload"
    }
    Assert-FailsWith -Action {
        & $smoke -MsiPath $msi -ExpectLauncher -ExpectDesktopInput:$Machine
    } -Message $expectedFailure
    Assert-Equal ($fixtureState.Actions -join ",") "/i,/x" "Uninstall runs after the smoke assertion fails"
    $expectedServiceChecks = if ($Machine) { 3 } else { 0 }
    Assert-Equal $fixtureState.ServiceChecks $expectedServiceChecks "Check machine service before install, after install and after uninstall"
}

function Test-DesktopInputServiceAuthoring {
    $source = Join-Path $repoRoot "workflows/package/windows-msi/assets/dockpipe.wxs"
    [xml]$installer = Get-Content -LiteralPath $source -Raw
    $namespaces = [Xml.XmlNamespaceManager]::new($installer.NameTable)
    $namespaces.AddNamespace("wix", "http://schemas.microsoft.com/wix/2006/wi")
    $service = $installer.SelectSingleNode("//wix:ServiceInstall[@Name='DockpipeDesktopInput']", $namespaces)
    $control = $service.ParentNode.SelectSingleNode("wix:ServiceControl", $namespaces)
    Assert-Equal $service.Start "auto" "Start on boot"
    Assert-Equal $service.Account "LocalSystem" "Machine service identity"
    Assert-Equal $control.GetAttribute("Start") "" "Install can complete before enrollment"
    Assert-Equal $control.Stop "both" "Stop before servicing or uninstall"
    Assert-Equal $control.Remove "uninstall" "Remove the machine service on uninstall"
}

function Test-BootWorkerAuthoring {
    $assets = Join-Path $repoRoot "workflows/package/windows-msi/assets"
    [xml]$installer = Get-Content -LiteralPath (Join-Path $assets "dockpipe-boot-worker.wxs") -Raw
    $namespaces = [Xml.XmlNamespaceManager]::new($installer.NameTable)
    $namespaces.AddNamespace("wix", "http://schemas.microsoft.com/wix/2006/wi")
    $product = $installer.SelectSingleNode("/wix:Wix/wix:Product", $namespaces)
    $package = $product.SelectSingleNode("wix:Package", $namespaces)
    $file = $product.SelectSingleNode("//wix:Directory[@Id='ProgramFiles64Folder']/wix:Directory[@Id='BootWorkerFolder']/wix:Component/wix:File", $namespaces)

    Assert-Equal $package.InstallScope "perMachine" "Boot worker installs to machine scope"
    Assert-Equal $file.Name "dockpipe.exe" "Protected CLI payload"
    $setup = $product.SelectSingleNode("//wix:File[@Id='BootWorkerSetupScript']", $namespaces)
    Assert-Equal $setup.Name "Register-BootWorker.ps1" "Installed service registration script"
    $upgrade = $product.SelectSingleNode("//wix:File[@Id='BootWorkerUpgradeScript']", $namespaces)
    Assert-Equal $upgrade.Name "Update-BootWorker.ps1" "Installed service upgrade script"
    Assert-Equal $product.SelectNodes("//wix:File", $namespaces).Count 3 "Only the CLI, setup and upgrade"
    Assert-Equal $product.SelectNodes("//wix:Environment | //wix:ServiceInstall | //wix:ServiceControl", $namespaces).Count 0 "Leave PATH and service registration alone"
    Assert-Equal $product.MajorUpgrade.Schedule "afterInstallInitialize" "Upgrade with rollback"

    $serviceProperty = $product.SelectSingleNode("wix:Property[@Id='DOCKPIPEBOOTWORKERSERVICESTART']", $namespaces)
    $serviceSearch = $serviceProperty.SelectSingleNode("wix:RegistrySearch", $namespaces)
    Assert-Equal $serviceProperty.Secure "yes" "Pass the service search result to the elevated MSI"
    Assert-Equal $serviceSearch.Root "HKLM" "Check machine service registration"
    Assert-Equal $serviceSearch.Key 'SYSTEM\CurrentControlSet\Services\DockpipeWorker' "Check only the boot worker service"
    Assert-Equal $serviceSearch.Name "Start" "Detect any registered startup mode"
    Assert-Equal $serviceSearch.Type "raw" "Detect the service registry value without probing the executable"
    Assert-Equal $serviceSearch.Win64 "yes" "Read the native registry"

    $blockUninstall = $product.SelectSingleNode("wix:CustomAction[@Id='BlockUninstallWithBootWorkerService']", $namespaces)
    Assert-Equal $blockUninstall.Error "Retire the DockpipeWorker service before uninstalling Dockpipe Boot Worker." "Explain how to retire the service"
    Assert-Equal $blockUninstall.Attributes.Count 2 "Use only an MSI error action"
    $uninstallCheck = $product.SelectSingleNode("wix:InstallExecuteSequence/wix:Custom[@Action='BlockUninstallWithBootWorkerService']", $namespaces)
    Assert-Equal $uninstallCheck.After "InstallValidate" "Check the resolved removal state"
    Assert-Equal $uninstallCheck.InnerText.Trim() 'Installed AND REMOVE="ALL" AND NOT UPGRADINGPRODUCTCODE AND DOCKPIPEBOOTWORKERSERVICESTART' `
        "Block direct full removal while the service exists and allow major upgrades"

    $buildScript = Get-Content -LiteralPath (Join-Path $assets "scripts/build.ps1") -Raw
    Assert-Equal ($buildScript.Contains($product.UpgradeCode)) $false "Separate upgrade family"

    Assert-FailsWith -Action {
        & (Join-Path $assets "scripts/build.ps1") -Version 0.6.0 -SourceExe unused -OutDir unused `
            -BootWorker -LauncherStageDir unused
    } -Message "The boot-worker MSI accepts only the Dockpipe CLI payload."
}

function Test-BootWorkerSmokeRejectsUnenrolledService {
    param([string]$Fixture)

    New-Item -ItemType Directory -Path $Fixture | Out-Null
    $env:ProgramW6432 = Join-Path $Fixture "Program Files"
    $env:ProgramData = Join-Path $Fixture "ProgramData"
    $env:LOCALAPPDATA = Join-Path $Fixture "LocalAppData"
    $env:APPDATA = Join-Path $Fixture "AppData"
    $env:TEMP = $Fixture
    $fixtureCli = Join-Path $env:ProgramW6432 "Dockpipe Worker/dockpipe.exe"
    $fixtureSetup = Join-Path $env:ProgramW6432 "Dockpipe Worker/Register-BootWorker.ps1"
    $fixtureUpgrade = Join-Path $env:ProgramW6432 "Dockpipe Worker/Update-BootWorker.ps1"
    $fixtureState = @{ Installed = $false; Actions = [Collections.Generic.List[string]]::new() }

    function Get-CimInstance {
        param([string]$ClassName, [string]$Filter)

        if ($fixtureState.Installed -and $Filter -eq "Name = 'DockpipeWorker'") {
            return @{ Name = "DockpipeWorker" }
        }
    }

    function Start-Process {
        param([string]$FilePath, [string[]]$ArgumentList, [switch]$Wait, [switch]$PassThru)

        Assert-Equal $FilePath "msiexec.exe" "Run Windows Installer"
        $action = $ArgumentList[0]
        $fixtureState.Actions.Add($action)
        if ($action -eq "/i") {
            New-FixtureFile -Path $fixtureCli
            New-FixtureFile -Path $fixtureSetup
            New-FixtureFile -Path $fixtureUpgrade
            $fixtureState.Installed = $true
        } elseif ($action -eq "/x") {
            Remove-Item -LiteralPath $fixtureCli
            Remove-Item -LiteralPath $fixtureSetup
            Remove-Item -LiteralPath $fixtureUpgrade
            $fixtureState.Installed = $false
        }
        return @{ ExitCode = 0 }
    }

    $msi = Join-Path $Fixture "boot-worker.msi"
    New-FixtureFile -Path $msi
    Assert-FailsWith -Action {
        & (Join-Path $repoRoot "workflows/package/windows-msi/assets/scripts/smoke-test.ps1") -MsiPath $msi -ExpectBootWorker
    } -Message "The boot-worker MSI registered a service before worker enrollment."
    Assert-Equal ($fixtureState.Actions -join ",") "/i,/x" "Uninstall the boot-worker fixture after failure"
}

function Test-BootWorkerCliCapability {
    param([string]$Fixture)

    $smoke = Join-Path $repoRoot 'workflows/package/windows-msi/assets/scripts/smoke-test.ps1'
    $tokens = $null
    $errors = $null
    $ast = [Management.Automation.Language.Parser]::ParseFile($smoke, [ref]$tokens, [ref]$errors)
    Assert-Equal $errors.Count 0 'Parse the boot-worker smoke script'
    $definition = $ast.Find({
        param($node)
        $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Assert-BootWorkerCliCapability'
    }, $true)
    . ([scriptblock]::Create($definition.Extent.Text))

    $fixtureCli = Join-Path $Fixture 'boot worker help.ps1'
    foreach ($scenario in @(
        @{ Usage = '  worker-service --state <directory>  Run the Windows boot worker'; ExitCode = 0; Works = $true }
        @{ Usage = '  worker --state <directory>  Run the ordinary worker'; ExitCode = 0; Works = $false }
        @{ Usage = '  worker-service --state-file <path>  Use a different option'; ExitCode = 0; Works = $false }
        @{ Usage = '  worker-service --state <directory>  Run the Windows boot worker'; ExitCode = 1; Works = $false }
    )) {
        Set-Content -LiteralPath $fixtureCli -Value @"
if ((`$args -join ' ') -cne 'remote --help') { throw 'Probe must request remote help only.' }
Write-Output '$($scenario.Usage)'
exit $($scenario.ExitCode)
"@
        if ($scenario.Works) {
            Assert-BootWorkerCliCapability -Path $fixtureCli
        } else {
            Assert-FailsWith -Action { Assert-BootWorkerCliCapability -Path $fixtureCli } `
                -Message 'Installed boot-worker CLI does not advertise remote worker-service --state.'
        }
    }
}

function Test-BootWorkerRegistration {
    param([ValidateSet('success', 'start failure', 'logon failure', 'readback failure', 'rollback failure', 'interrupted', 'interrupted failure', 'late task restart')][string]$Scenario)

    $script = Join-Path $repoRoot "workflows/package/windows-msi/assets/scripts/Register-BootWorker.ps1"
    $tokens = $null
    $errors = $null
    $ast = [Management.Automation.Language.Parser]::ParseFile($script, [ref]$tokens, [ref]$errors)
    Assert-Equal $errors.Count 0 "Parse the boot-worker setup script"
    $wait = $ast.Find({
        param($node)
        $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Wait-BootWorkerStatus'
    }, $true)
    . ([scriptblock]::Create($wait.Extent.Text))
    $registration = $ast.Find({
        param($node)
        $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Register-BootWorker'
    }, $true)
    $register = [scriptblock]::Create($registration.Body.Extent.Text.TrimStart('{').TrimEnd('}'))

    $serviceName = 'DockpipeWorker'
    $commands = [Collections.Generic.List[string]]::new()
    $service = [pscustomobject]@{ Status = 'Stopped'; Commands = $commands }
    $service | Add-Member -MemberType ScriptMethod -Name WaitForStatus -Value {
        param($Status, $Timeout)
        Assert-Equal $this.Status $Status 'Observe the SCM result'
        Assert-Equal $Timeout.TotalSeconds 30 'Bound the service transition'
    }
    $service | Add-Member -MemberType ScriptMethod -Name Dispose -Value { }
    $task = [pscustomobject]@{ Enabled = $true; Running = $true; Commands = $commands }
    $task | Add-Member -MemberType ScriptMethod -Name GetInstances -Value {
        if ($this.Running) { return ,@('running') }
        return ,@()
    }
    $task | Add-Member -MemberType ScriptMethod -Name Stop -Value {
        Assert-Equal $this.Enabled $false 'Disable the task before stopping it'
        $this.Commands.Add('stop task')
        $this.Running = $false
    }
    $task | Add-Member -MemberType ScriptMethod -Name Run -Value {
        Assert-Equal $this.Enabled $true 'Restore the task after removing the candidate service'
        $this.Commands.Add('restart task')
        $this.Running = $true
    }

    $credential = [PSCredential]::new('HOST\worker', (ConvertTo-SecureString 'fixture' -AsPlainText -Force))
    $expectedCommand = '"C:\Program Files\Dockpipe Worker\dockpipe.exe" remote worker-service --state "C:\worker"'

    function Get-AccountSid { param([string]$Account) return $Account }

    function New-Service {
        param($Name, $DisplayName, $BinaryPathName, $Credential, $StartupType)
        Assert-Equal $Name $serviceName 'Register only the boot service'
        Assert-Equal $StartupType 'Manual' 'Keep automatic startup disarmed until ready'
        Assert-Equal $BinaryPathName $expectedCommand 'Use the installed CLI and existing state'
        Assert-Equal $Credential.UserName 'HOST\worker' 'Pass the selected account to SCM'
        $commands.Add('register')
    }

    function Get-Service {
        param($Name)
        Assert-Equal $Name $serviceName 'Observe the boot service by a fresh controller'
        return $service
    }

    function Start-Service {
        param($Name)
        Assert-Equal $Name $serviceName 'Start by name to preserve the caller-owned controller'
        Assert-Equal $task.Running $false 'Stop the old worker before starting SCM'
        $commands.Add('start service')
        if ($Scenario -eq 'logon failure') {
            $logonError = [ComponentModel.Win32Exception]::new(1069)
            throw [InvalidOperationException]::new('fixture SCM wrapper', $logonError)
        }
        if ($Scenario -notin @('success', 'readback failure', 'interrupted')) {
            throw 'fixture startup failure'
        }
        $service.Status = 'Running'
    }

    function Stop-Service {
        param($Name)
        Assert-Equal $Name $serviceName 'Stop by name to preserve the caller-owned controller'
        $commands.Add('stop service')
        $service.Status = 'Stopped'
    }

    function Set-Service {
        param($Name, $StartupType)
        $commands.Add("startup $StartupType")
    }

    function Get-CimInstance {
        param($ClassName, $Filter)
        Assert-Equal $Filter "Name = 'DockpipeWorker'" 'Query only the boot service'
        $startMode = if ($Scenario -eq 'readback failure') { 'Manual' } else { 'Auto' }
        return @{ PathName = $expectedCommand; StartMode = $startMode; StartName = $credential.UserName; State = $service.Status }
    }

    function Invoke-CimMethod {
        param($InputObject, $MethodName)
        Assert-Equal $MethodName 'Delete' 'Remove only the failed registration'
        $commands.Add('delete service')
        return @{ ReturnValue = $(if ($Scenario -eq 'rollback failure') { 5 } else { 0 }) }
    }

    function Remove-ItemProperty {
        param($LiteralPath, $Name)
        Assert-Equal $LiteralPath 'fixture-journal' 'Clear the same setup journal'
        Assert-Equal $Name 'PendingSetup' 'Clear only the completed setting'
        $commands.Add('clear journal')
    }

    function Set-ItemProperty {
        param($LiteralPath, $Name, $Value)
        Assert-Equal $LiteralPath 'fixture-journal' 'Update the same setup journal'
        Assert-Equal $Name 'PendingSetup' 'Update only the current handoff'
        Assert-Equal ($Value | ConvertFrom-Json).task_running $true 'Persist observed worker activity before stopping'
        $commands.Add('persist running state')
    }

    if ($Scenario -in @('interrupted', 'interrupted failure', 'late task restart')) {
        $lateTask = $Scenario -eq 'late task restart'
        $task.Enabled = $lateTask
        $task.Running = $lateTask
        $pending = @{ task_enabled = $true; task_running = (-not $lateTask) }
        $existing = @{ State = 'Stopped'; StartMode = 'Disabled' }
        $arguments = @{
            Command = $expectedCommand; Account = $credential; LegacyTask = $task
            PendingSetup = $pending; ExistingService = $existing; Journal = 'fixture-journal'
        }

        if ($Scenario -eq 'interrupted') {
            & $register @arguments
            Assert-Equal ($commands -join ',') 'startup Manual,start service,startup Automatic,clear journal' 'Resume the existing matching service'
            Assert-Equal $task.Enabled $false 'Keep the scheduled worker retired'
        } else {
            Assert-FailsWith -Action { & $register @arguments } -Message 'fixture startup failure'
            $expected = 'startup Manual,start service,startup Disabled,delete service,restart task,clear journal'
            if ($lateTask) {
                $expected = 'persist running state,stop task,' + $expected
            }
            Assert-Equal ($commands -join ',') $expected 'Restore the worker that the resumed setup stopped'
            Assert-Equal $task.Running $true 'Recover the pre-interruption worker state'
        }
    } elseif ($Scenario -eq 'success') {
        & $register -Command $expectedCommand -Account $credential -LegacyTask $task
        Assert-Equal ($commands -join ',') 'register,stop task,start service,startup Automatic' 'Boot service handoff order'
        Assert-Equal $task.Enabled $false 'Retire the scheduled worker'
    } elseif ($Scenario -in @('start failure', 'logon failure')) {
        $expectedFailure = 'fixture startup failure'
        if ($Scenario -eq 'logon failure') {
            $expectedFailure = 'Verify its password and the Log on as a service right'
        }
        Assert-FailsWith -Action { & $register -Command $expectedCommand -Account $credential -LegacyTask $task } `
            -Message $expectedFailure
        Assert-Equal ($commands -join ',') 'register,stop task,start service,startup Disabled,delete service,restart task' 'Roll back before restoring the task'
        Assert-Equal $task.Running $true 'Restore the previously running worker'
    } elseif ($Scenario -eq 'readback failure') {
        Assert-FailsWith -Action { & $register -Command $expectedCommand -Account $credential -LegacyTask $task } `
            -Message 'Windows did not confirm the expected running boot service and account'
        Assert-Equal ($commands -join ',') 'register,stop task,start service,startup Automatic,startup Disabled,stop service,delete service,restart task' 'Stop the running service before deleting it and restoring the task'
        Assert-Equal $task.Running $true 'Restore the previously running worker'
    } else {
        Assert-FailsWith -Action { & $register -Command $expectedCommand -Account $credential -LegacyTask $task } `
            -Message 'The service could not be safely removed'
        Assert-Equal ($commands -join ',') 'register,stop task,start service,startup Disabled,delete service' 'Do not start both workers when rollback fails'
        Assert-Equal $task.Enabled $false 'Leave the scheduled task stopped if rollback is uncertain'
    }
}

function Test-BootWorkerPendingTransactionGate {
    $setupRegistry = 'fixture registry'
    $scripts = Join-Path $repoRoot 'workflows/package/windows-msi/assets/scripts'
    foreach ($fixture in @(
        @{ Script = 'Register-BootWorker.ps1'; Property = 'PendingUpgrade'; Message = 'upgrade is pending' }
        @{ Script = 'Update-BootWorker.ps1'; Property = 'PendingSetup'; Message = 'registration is pending' }
    )) {
        $tokens = $null
        $errors = $null
        $ast = [Management.Automation.Language.Parser]::ParseFile(
            (Join-Path $scripts $fixture.Script), [ref]$tokens, [ref]$errors)
        Assert-Equal $errors.Count 0 "Parse $($fixture.Script)"
        $guard = $ast.Find({
            param($node)
            $node -is [Management.Automation.Language.IfStatementAst] -and
                $node.Clauses[0].Item1.Extent.Text -eq 'Test-Path -LiteralPath $setupRegistry' -and
                $node.Extent.Text.Contains('Get-ItemProperty')
        }, $true)

        function Test-Path { param($LiteralPath) return $true }
        function Get-ItemProperty { param($LiteralPath) return [pscustomobject]@{ $fixture.Property = '{}' } }
        Assert-FailsWith -Action ([scriptblock]::Create($guard.Extent.Text)) -Message $fixture.Message
    }
}

function Test-BootWorkerUpgrade {
    param([ValidateSet('success', 'stopped', 'reboot', 'reboot journal error', 'rollback', 'changed binary', 'busy', 'shutdown timeout', 'recover previous', 'recover busy', 'recover installed', 'recover reboot', 'unknown installer', 'changed service')][string]$Scenario)

    $script = Join-Path $repoRoot 'workflows/package/windows-msi/assets/scripts/Update-BootWorker.ps1'
    $tokens = $null
    $errors = $null
    $ast = [Management.Automation.Language.Parser]::ParseFile($script, [ref]$tokens, [ref]$errors)
    Assert-Equal $errors.Count 0 'Parse the boot-worker upgrade script'
    foreach ($name in @('Update-WorkerPackage', 'Get-MsiComparableVersion', 'Resume-WorkerUpgrade')) {
        $definition = $ast.Find({
            param($node)
            $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name
        }, $true)
        Set-Item -LiteralPath "Function:$name" -Value ([scriptblock]::Create($definition.Body.Extent.Text.TrimStart('{').TrimEnd('}')))
    }
    Assert-Equal ((Get-MsiComparableVersion '0.6.10.0') -gt (Get-MsiComparableVersion '0.6.9.1')) $true 'Compare versions numerically'
    Assert-Equal (Get-MsiComparableVersion '0.6.10.8') ([version]'0.6.10') 'Ignore the fourth MSI version field'

    $serviceName = 'DockpipeWorker'
    $commands = [Collections.Generic.List[string]]::new()
    $service = [pscustomobject]@{
        Status = $(if ($Scenario -eq 'stopped' -or $Scenario -like 'recover*' -or $Scenario -eq 'unknown installer' -or $Scenario -eq 'changed service') { 'Stopped' } else { 'Running' })
        Commands = $commands
        Scenario = $Scenario
    }
    $service | Add-Member -MemberType ScriptMethod -Name Stop -Value {
        $this.Commands.Add('stop')
        $this.Status = 'Stopped'
    }
    $service | Add-Member -MemberType ScriptMethod -Name Start -Value {
        $this.Commands.Add('start')
        $this.Status = 'Running'
    }
    $service | Add-Member -MemberType ScriptMethod -Name WaitForStatus -Value {
        param($Status, $Timeout)
        if ($this.Scenario -eq 'shutdown timeout' -and $Status -eq 'Stopped') {
            throw 'Timed out waiting for the worker to stop'
        }
        Assert-Equal $this.Status $Status 'Wait for the requested SCM state'
    }
    $service | Add-Member -MemberType ScriptMethod -Name Dispose -Value { }

    function Get-Service { param($Name) Assert-Equal $Name 'DockpipeWorker' 'Target the existing service'; return $service }
    function Assert-ServiceRegistration {
        param($Expected, $StartMode)
        Assert-Equal $Expected.StartName 'HOST\worker' 'Retain the registered account'
    }
    function Save-WorkerUpgrade { param($Record) $commands.Add("journal $($Record.phase)") }
    function Clear-WorkerUpgrade {
        $commands.Add('clear journal')
        if ($Scenario -eq 'reboot journal error') {
            throw 'Could not clear the journal'
        }
    }
    function Set-Service {
        param($Name, $StartupType)
        Assert-Equal $Name 'DockpipeWorker' 'Change startup for only the boot worker'
        $commands.Add("startup $StartupType")
    }
    function Get-FileHash {
        param($LiteralPath, $Algorithm)
        $changed = $Scenario -eq 'changed binary' -and $commands.Contains('install')
        return @{ Hash = $(if ($changed) { 'different' } else { 'old' }) }
    }
    function Get-Item { param($LiteralPath) return @{ PSIsContainer = $false; Attributes = [IO.FileAttributes]::Normal } }
    function Test-Path { param($LiteralPath, $PathType) return $true }
    function Get-InstalledProductVersion {
        param($Installer, $ProductCode)
        $commands.Add("verify $ProductCode")
        if ($ProductCode -eq 'old') { return '0.6.41' }
        return '0.6.42.0'
    }
    function Install-UpgradeMsi {
        param($PackagePath)
        Assert-Equal $service.Status 'Stopped' 'Wait for the worker to stop before install'
        $commands.Add('install')
        switch ($Scenario) {
            'busy' { return 1618 }
            'reboot' { return 3010 }
            'reboot journal error' { return 3010 }
            'rollback' { return 1603 }
            'changed binary' { return 1603 }
            default { return 0 }
        }
    }

    $upgrade = @{ NewProduct = 'new'; NewVersion = [version]'0.6.42'; PreviousProduct = 'old'; PreviousVersion = [version]'0.6.41' }
    $observedExit = 0
    $arguments = @{
        Upgrade = $upgrade; Registration = @{ StartName = 'HOST\worker'; PathName = 'dockpipe.exe remote worker-service'; StartMode = 'Auto' }
        PackagePath = 'fixture.msi'; InstalledCli = 'dockpipe.exe'; InstallerExit = [ref]$observedExit; PackageHash = 'trusted-package'
    }
    $record = @{
        schema = 1; phase = 'prepared'; command = $arguments.Registration.PathName; account = $arguments.Registration.StartName
        packageHash = 'trusted-package'; wasRunning = $true; previousHash = 'old'
        previousProduct = 'old'; previousVersion = '0.6.41'
        newProduct = 'new'; newVersion = '0.6.42'
    }
    $resume = @{
        Record = $record; Registration = $arguments.Registration; InstalledCli = 'dockpipe.exe'; PackageHash = 'trusted-package'
    }
    switch ($Scenario) {
        'recover previous' {
            Assert-Equal (Resume-WorkerUpgrade @resume) 0 'Recover the original installation'
            Assert-Equal ($commands -join ',') 'verify old,start,startup Automatic,clear journal' 'Verify and restore the previously running service'
        }
        'recover busy' {
            $record.phase = 'installer-busy'
            $record.exitCode = 1618
            Assert-Equal (Resume-WorkerUpgrade @resume) 0 'Recover after the competing transaction has finished'
            Assert-Equal ($commands -join ',') 'verify old,start,startup Automatic,clear journal' 'Verify the previous product before restarting'
        }
        'recover installed' {
            $record.phase = 'installed'
            $record.exitCode = 0
            Assert-Equal (Resume-WorkerUpgrade @resume) 0 'Recover the completed installer transaction'
            Assert-Equal ($commands -join ',') 'verify new,start,startup Automatic,clear journal' 'Start the verified upgraded installation without rerunning the installer'
        }
        'recover reboot' {
            $record.phase = 'installed'
            $record.exitCode = 3010
            Assert-Equal (Resume-WorkerUpgrade @resume) 3010 'Preserve the reboot-required result after interruption'
            Assert-Equal ($commands -join ',') 'verify new,startup Automatic,clear journal' 'Restore boot startup and wait for reboot'
        }
        'unknown installer' {
            $record.phase = 'installing'
            Assert-FailsWith -Action { Resume-WorkerUpgrade @resume } -Message 'no verified outcome'
            Assert-Equal $commands.Count 0 'Leave an unknown installation untouched'
        }
        'changed service' {
            $record.account = 'HOST\different'
            Assert-FailsWith -Action { Resume-WorkerUpgrade @resume } -Message 'different artifact or worker registration'
            Assert-Equal $commands.Count 0 'Leave a different service untouched'
        }
        'success' {
            Assert-Equal (Update-WorkerPackage @arguments) 0 'Upgrade succeeds'
            Assert-Equal ($commands -join ',') 'journal prepared,startup Manual,stop,journal installing,install,verify new,journal installed,start,startup Automatic,clear journal' 'Restart the existing running worker on the new version'
        }
        'stopped' {
            Assert-Equal (Update-WorkerPackage @arguments) 0 'Upgrade succeeds when the service was stopped'
            Assert-Equal ($commands -join ',') 'journal prepared,startup Manual,journal installing,install,verify new,journal installed,startup Automatic,clear journal' 'Leave a previously stopped service stopped'
        }
        'reboot' {
            Assert-Equal (Update-WorkerPackage @arguments) 3010 'Preserve the restart-required status'
            Assert-Equal ($commands -join ',') 'journal prepared,startup Manual,stop,journal installing,install,verify new,journal installed,startup Automatic,clear journal' 'Leave the automatic service stopped until reboot'
        }
        'reboot journal error' {
            Assert-FailsWith -Action { Update-WorkerPackage @arguments } -Message 'Could not clear the journal'
            Assert-Equal $observedExit 3010 'Retain the reboot-required result even if journal cleanup fails'
        }
        'rollback' {
            Assert-FailsWith -Action { Update-WorkerPackage @arguments } -Message 'Windows Installer returned 1603'
            Assert-Equal ($commands -join ',') 'journal prepared,startup Manual,stop,journal installing,install,verify old,journal prepared,start,startup Automatic,clear journal' 'Restart only the verified previous product'
        }
        'changed binary' {
            Assert-FailsWith -Action { Update-WorkerPackage @arguments } -Message 'Windows Installer returned 1603'
            Assert-Equal ($commands -join ',') 'journal prepared,startup Manual,stop,journal installing,install' 'Keep an unverified binary stopped'
        }
        'shutdown timeout' {
            Assert-FailsWith -Action { Update-WorkerPackage @arguments } -Message 'Timed out waiting for the worker to stop'
            Assert-Equal ($commands -join ',') 'journal prepared,startup Manual,stop,startup Automatic' 'Restore startup before any installer attempt'
            Assert-Equal $observedExit 0 'The installer was not started'
        }
        'busy' {
            Assert-FailsWith -Action { Update-WorkerPackage @arguments } -Message 'Another Windows Installer transaction is in progress'
            Assert-Equal ($commands -join ',') 'journal prepared,startup Manual,stop,journal installing,install,journal installer-busy' 'Record the known rejection without starting the worker'
            Assert-Equal $observedExit 1618 'The installer rejected this package before starting a transaction'
        }
    }
}

$testRoot = Join-Path ([IO.Path]::GetTempPath()) ("dockpipe-msi-binding-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $testRoot | Out-Null
$originalEnvironment = @{}
foreach ($variable in @("DOCKPIPE_ADAPTER_0", "DOCKPIPE_WINDOWS_DESKTOP_INPUT_STAGE", "DOCKPIPE_WINDOWS_BOOT_WORKER_QUALIFICATION",
    "RUNNER_TEMP", "TEMP",
    "LOCALAPPDATA", "APPDATA", "ProgramW6432", "ProgramData")) {
    $originalEnvironment[$variable] = [Environment]::GetEnvironmentVariable($variable)
}

try {
    Test-MsiBinaryArchitecture -Fixture $testRoot
    Test-MsiLicenseRendering -Fixture $testRoot
    Test-PackageSnapshotComparison
    Test-DesktopInputServiceAuthoring
    Test-BootWorkerAuthoring
    Test-BootWorkerSmokeRejectsUnenrolledService -Fixture (Join-Path $testRoot "boot worker smoke")
    Test-BootWorkerCliCapability -Fixture $testRoot
    Test-BootWorkerPendingTransactionGate
    foreach ($scenario in @('success', 'start failure', 'logon failure', 'readback failure', 'rollback failure', 'interrupted', 'interrupted failure', 'late task restart')) {
        Test-BootWorkerRegistration -Scenario $scenario
    }
    foreach ($scenario in @('success', 'stopped', 'reboot', 'reboot journal error', 'rollback', 'changed binary', 'busy', 'shutdown timeout', 'recover previous', 'recover busy', 'recover installed', 'recover reboot', 'unknown installer', 'changed service')) {
        Test-BootWorkerUpgrade -Scenario $scenario
    }
    Test-ReleaseEntrypoints -Fixture (Join-Path $testRoot "checkout with spaces")
    Test-SmokeCleanupAndScope -Fixture (Join-Path $testRoot "per user smoke") -Machine $false
    Test-SmokeCleanupAndScope -Fixture (Join-Path $testRoot "machine smoke") -Machine $true
    Test-SmokeCleanupAndScope -Fixture (Join-Path $testRoot "failed install") -Machine $false -InstallFails
} finally {
    foreach ($variable in $originalEnvironment.Keys) {
        [Environment]::SetEnvironmentVariable($variable, $originalEnvironment[$variable])
    }
    Remove-Item -LiteralPath $testRoot -Recurse -Force
}
Write-Host "MSI argument binding, scope, cleanup, license, architecture and snapshot checks passed"

& (Join-Path $PSScriptRoot '../../../build/desktop/tests/native-symbols.Tests.ps1')
