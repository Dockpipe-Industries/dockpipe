# Upgrade the installed CLI without replacing the Windows service registration.
#Requires -RunAsAdministrator
[CmdletBinding(SupportsShouldProcess, ConfirmImpact = 'High')]
param(
    [Parameter(Mandatory)][string]$MsiPath,
    [Parameter(Mandatory)][ValidatePattern('\A[0-9a-fA-F]{64}\z')][string]$ExpectedSha256
)

$ErrorActionPreference = 'Stop'
$serviceName = 'DockpipeWorker'
$setupRegistry = 'HKLM:\SOFTWARE\DockpipeBootWorkerSetup'
$upgradeCode = '{85E34E68-9981-43F9-BC06-8037278357C4}'

function Get-MsiProperty {
    param($Database, [ValidateSet('UpgradeCode', 'ProductCode', 'ProductVersion', 'ALLUSERS')][string]$Name)

    $view = $Database.OpenView(('SELECT `Value` FROM `Property` WHERE `Property` = ''{0}''' -f $Name))
    try {
        $null = $view.Execute()
        $record = $view.Fetch()
        if (-not $record) {
            throw "The MSI is missing its $Name property."
        }
        try {
            return $record.GetType().InvokeMember('StringData', 'GetProperty', $null, $record, @(1))
        } finally {
            $null = [Runtime.InteropServices.Marshal]::FinalReleaseComObject($record)
        }
    } finally {
        $null = $view.Close()
        $null = [Runtime.InteropServices.Marshal]::FinalReleaseComObject($view)
    }
}

function Get-InstalledProductVersion {
    param($Installer, [string]$ProductCode)

    $state = $Installer.GetType().InvokeMember('ProductState', 'GetProperty', $null, $Installer, @($ProductCode))
    if ($state -ne 5) {
        throw 'The expected Dockpipe Boot Worker product is not installed.'
    }
    return $Installer.GetType().InvokeMember('ProductInfo', 'GetProperty', $null, $Installer, @($ProductCode, 'VersionString'))
}

function Get-MsiComparableVersion {
    param([string]$Value)

    $version = [version]$Value
    if ($version.Build -lt 0) {
        throw 'Windows Installer product versions must have at least three fields.'
    }
    # Windows Installer compares only the first three ProductVersion fields.
    return [version]::new($version.Major, $version.Minor, $version.Build)
}

function Get-MsiUpgrade {
    param($Installer, [string]$PackagePath)

    $database = $Installer.OpenDatabase($PackagePath, 0)
    try {
        if ((Get-MsiProperty $database UpgradeCode) -ine $upgradeCode -or
            (Get-MsiProperty $database ALLUSERS) -cne '1') {
            throw 'Select a machine-wide Dockpipe Boot Worker MSI.'
        }
        $newProduct = Get-MsiProperty $database ProductCode
        $newVersion = Get-MsiComparableVersion (Get-MsiProperty $database ProductVersion)
    } finally {
        $null = [Runtime.InteropServices.Marshal]::FinalReleaseComObject($database)
    }

    $related = $Installer.GetType().InvokeMember('RelatedProducts', 'GetProperty', $null, $Installer, @($upgradeCode))
    try {
        if ($related.Count -ne 1) {
            throw 'Windows Installer must report exactly one installed Dockpipe Boot Worker product.'
        }
        $previousProduct = $related.GetType().InvokeMember('Item', 'GetProperty', $null, $related, @(0))
    } finally {
        $null = [Runtime.InteropServices.Marshal]::FinalReleaseComObject($related)
    }

    $previousVersion = Get-MsiComparableVersion (Get-InstalledProductVersion $Installer $previousProduct)
    if ($newProduct -ieq $previousProduct -or $newVersion -le $previousVersion) {
        throw 'Select a newer Dockpipe Boot Worker MSI with a different product code.'
    }
    return [pscustomobject]@{
        NewProduct = $newProduct
        NewVersion = $newVersion
        PreviousProduct = $previousProduct
        PreviousVersion = $previousVersion
    }
}

function Get-BootService {
    Get-CimInstance -ClassName Win32_Service -Filter "Name = '$serviceName'"
}

function Assert-ServiceRegistration {
    param($Expected, [string]$StartMode = $Expected.StartMode)

    $current = Get-BootService
    if (-not $current -or $current.PathName -cne $Expected.PathName -or
        $current.StartName -ine $Expected.StartName -or $current.StartMode -ne $StartMode) {
        throw 'The service registration changed during the upgrade. Inspect Windows Services before starting it.'
    }
}

function Install-UpgradeMsi {
    param([string]$PackagePath)

    $msiexec = Join-Path ([Environment]::SystemDirectory) 'msiexec.exe'
    $install = Start-Process -FilePath $msiexec -ArgumentList @('/i', ('"{0}"' -f $PackagePath), '/qn', '/norestart') `
        -Wait -PassThru
    return $install.ExitCode
}

function Save-WorkerUpgrade {
    param($Record)

    if (-not (Test-Path -LiteralPath $setupRegistry)) {
        $null = New-Item -Path $setupRegistry
    }
    $null = New-ItemProperty -LiteralPath $setupRegistry -Name PendingUpgrade -PropertyType String `
        -Value ($Record | ConvertTo-Json -Compress) -Force
}

function Clear-WorkerUpgrade {
    Remove-ItemProperty -LiteralPath $setupRegistry -Name PendingUpgrade
}

function Resume-WorkerUpgrade {
    param($Installer, $Record, $Registration, [string]$InstalledCli, [string]$PackageHash)

    if ($Record.schema -ne 1 -or $Record.packageHash -ine $PackageHash -or
        $Record.command -cne $Registration.PathName -or $Record.account -ine $Registration.StartName -or
        $Record.wasRunning -isnot [bool]) {
        throw 'The saved upgrade belongs to a different artifact or worker registration. Inspect its outcome before retrying.'
    }

    if ($Record.phase -eq 'prepared' -or ($Record.phase -eq 'installer-busy' -and $Record.exitCode -eq 1618)) {
        $version = Get-MsiComparableVersion (Get-InstalledProductVersion $Installer $Record.previousProduct)
        if ($version -ne [version]$Record.previousVersion -or
            (Get-FileHash -LiteralPath $InstalledCli -Algorithm SHA256).Hash -ine $Record.previousHash) {
            throw 'The previous worker installation could not be verified. Inspect it before restarting the service.'
        }
        $exitCode = 0
    } elseif ($Record.phase -eq 'installed' -and $Record.exitCode -in @(0, 3010)) {
        $version = Get-MsiComparableVersion (Get-InstalledProductVersion $Installer $Record.newProduct)
        if ($version -ne [version]$Record.newVersion) {
            throw 'The recorded worker upgrade could not be verified. Inspect the installation before restarting the service.'
        }
        $exitCode = [int]$Record.exitCode
    } else {
        throw 'The interrupted Windows Installer attempt has no verified outcome. Inspect Windows Installer and Dockpipe Worker before restarting the service.'
    }

    Assert-ServiceRegistration $Registration
    if ($Record.wasRunning -and $exitCode -ne 3010) {
        $service = Get-Service -Name $serviceName
        try {
            if ($service.Status -eq 'StopPending') {
                $service.WaitForStatus('Stopped', [TimeSpan]::FromSeconds(40))
                $service.Refresh()
            }
            if ($service.Status -eq 'Stopped') {
                $service.Start()
            } elseif ($service.Status -notin @('StartPending', 'Running')) {
                throw 'Wait for the current service transition to finish before recovering the upgrade.'
            }
            $service.WaitForStatus('Running', [TimeSpan]::FromSeconds(30))
        } finally {
            $service.Dispose()
        }
    }

    Set-Service -Name $serviceName -StartupType Automatic
    Assert-ServiceRegistration $Registration -StartMode Auto
    Clear-WorkerUpgrade
    return $exitCode
}

function Update-WorkerPackage {
    param($Installer, $Upgrade, $Registration, [string]$PackagePath, [string]$InstalledCli, [ref]$InstallerExit, [string]$PackageHash)

    Assert-ServiceRegistration $Registration
    $service = Get-Service -Name $serviceName
    try {
        if ($service.Status -notin @('Running', 'Stopped')) {
            throw 'Wait for the current service transition to finish before upgrading.'
        }
        $wasRunning = $service.Status -eq 'Running'
        $previousHash = (Get-FileHash -LiteralPath $InstalledCli -Algorithm SHA256).Hash
        $record = @{
            schema = 1; phase = 'prepared'; command = $Registration.PathName; account = $Registration.StartName
            packageHash = $PackageHash; wasRunning = $wasRunning; previousHash = $previousHash
            previousProduct = $Upgrade.PreviousProduct; previousVersion = $Upgrade.PreviousVersion.ToString()
            newProduct = $Upgrade.NewProduct; newVersion = $Upgrade.NewVersion.ToString()
        }
        Save-WorkerUpgrade $record
        try {
            # Keep Windows from starting an installation whose result is still unknown.
            Set-Service -Name $serviceName -StartupType Manual
            Assert-ServiceRegistration $Registration -StartMode Manual
            if ($wasRunning) {
                $service.Stop()
                $service.WaitForStatus('Stopped', [TimeSpan]::FromSeconds(40))
            }

            Assert-ServiceRegistration $Registration -StartMode Manual
        } catch {
            try {
                Assert-ServiceRegistration $Registration -StartMode Manual
                Set-Service -Name $serviceName -StartupType Automatic
                Assert-ServiceRegistration $Registration
            } catch {
                Write-Warning "Could not restore the previous service startup mode before installation. $($_.Exception.Message)"
            }
            throw
        }

        $record.phase = 'installing'
        Save-WorkerUpgrade $record
        $InstallerExit.Value = $null
        $InstallerExit.Value = Install-UpgradeMsi $PackagePath
        $installExit = $InstallerExit.Value
        if ($installExit -eq 1618) {
            $record.phase = 'installer-busy'
            $record.exitCode = $installExit
            Save-WorkerUpgrade $record
            throw 'Another Windows Installer transaction is in progress. Finish it, then rerun this command to recover Dockpipe Worker.'
        }

        if ($installExit -notin @(0, 3010)) {
            $recovery = 'The service remains stopped with Manual startup.'
            try {
                Assert-ServiceRegistration $Registration -StartMode Manual
                if ((Test-Path -LiteralPath $InstalledCli -PathType Leaf) -and
                    (Get-FileHash -LiteralPath $InstalledCli -Algorithm SHA256).Hash -eq $previousHash) {
                    $previousVersion = Get-MsiComparableVersion (Get-InstalledProductVersion $Installer $Upgrade.PreviousProduct)
                    if ($previousVersion -eq $Upgrade.PreviousVersion) {
                        $record.phase = 'prepared'
                        Save-WorkerUpgrade $record
                        if ($wasRunning) {
                            $service.Start()
                            $service.WaitForStatus('Running', [TimeSpan]::FromSeconds(30))
                            $recovery = 'The previous service was restarted.'
                        } else {
                            $recovery = 'The verified previous service remains stopped.'
                        }
                        Set-Service -Name $serviceName -StartupType Automatic
                        Assert-ServiceRegistration $Registration
                        Clear-WorkerUpgrade
                    }
                }
            } catch {
                $recovery = "Could not confirm recovery of the previous service. $($_.Exception.Message)"
            }
            throw "Windows Installer returned $installExit. $recovery"
        }

        Assert-ServiceRegistration $Registration -StartMode Manual
        $installedVersion = Get-MsiComparableVersion (Get-InstalledProductVersion $Installer $Upgrade.NewProduct)
        if ($installedVersion -ne $Upgrade.NewVersion) {
            throw 'Windows Installer did not register the expected boot-worker product version.'
        }
        if ($installExit -ne 3010) {
            $updated = Get-Item -LiteralPath $InstalledCli
            if ($updated.PSIsContainer -or ($updated.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
                throw 'The upgraded Dockpipe CLI is not a regular executable.'
            }
        }
        $record.phase = 'installed'
        $record.exitCode = $installExit
        Save-WorkerUpgrade $record

        if ($installExit -eq 3010) {
            Set-Service -Name $serviceName -StartupType Automatic
            Assert-ServiceRegistration $Registration
            Clear-WorkerUpgrade
            return 3010
        }
        if ($wasRunning) {
            $service.Start()
            $service.WaitForStatus('Running', [TimeSpan]::FromSeconds(30))
        }
        Set-Service -Name $serviceName -StartupType Automatic
        Assert-ServiceRegistration $Registration
        Clear-WorkerUpgrade
        return 0
    } finally {
        $service.Dispose()
    }
}

$programFiles = [Environment]::GetFolderPath('ProgramFiles')
$installedFolder = Join-Path $programFiles 'Dockpipe Worker'
if ($PSScriptRoot -ine $installedFolder) {
    throw 'Run this script from the installed Dockpipe Worker folder using elevated 64-bit Windows PowerShell.'
}
$installed = Get-Item -LiteralPath $installedFolder
$cli = Get-Item -LiteralPath (Join-Path $installedFolder 'dockpipe.exe')
if (($installed.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
    $cli.PSIsContainer -or ($cli.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
    throw 'The installed Dockpipe Worker folder and executable must be regular local paths.'
}
$source = Get-Item -LiteralPath $MsiPath
if ($source.PSIsContainer -or $source.Extension -ine '.msi' -or
    $source.FullName -notmatch '^[a-zA-Z]:\\' -or ($source.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
    throw 'Select a Dockpipe Boot Worker MSI from a local drive.'
}
if (-not $PSCmdlet.ShouldProcess($serviceName, "Upgrade from $($source.FullName)")) {
    return
}

$setupLock = [Threading.Mutex]::new($false, 'Global\DockpipeBootWorkerSetup')
$ownsSetupLock = $false
$stage = $null
$packagePath = $null
$installer = $null
$installerExit = 0
$upgradeExit = 0
try {
    try {
        $ownsSetupLock = $setupLock.WaitOne(0)
    } catch [Threading.AbandonedMutexException] {
        $ownsSetupLock = $true
    }
    if (-not $ownsSetupLock) {
        throw 'Another Dockpipe boot-worker setup is in progress.'
    }

    $registration = Get-BootService
    $commandPattern = '^"' + [regex]::Escape($cli.FullName) + '" remote worker-service --state "[a-zA-Z]:\\[^%"\r\n]+"$'
    if (-not $registration -or $registration.PathName -notmatch $commandPattern -or $registration.StartMode -notin @('Auto', 'Manual')) {
        throw 'The expected Dockpipe boot service is missing or has a different startup policy. Inspect Windows Services.'
    }

    $pendingUpgrade = $null
    if (Test-Path -LiteralPath $setupRegistry) {
        $saved = Get-ItemProperty -LiteralPath $setupRegistry
        if ($saved.PSObject.Properties.Name -contains 'PendingSetup') {
            throw 'Dockpipe Worker registration is pending. Recover registration before running the updater.'
        }
        if ($saved.PSObject.Properties.Name -contains 'PendingUpgrade') {
            $pendingUpgrade = $saved.PendingUpgrade | ConvertFrom-Json
            if (-not $pendingUpgrade) {
                throw 'The saved Dockpipe Worker upgrade record is invalid.'
            }
        }
    }
    $installer = New-Object -ComObject 'WindowsInstaller.Installer'
    if ($pendingUpgrade) {
        $upgradeExit = Resume-WorkerUpgrade $installer $pendingUpgrade $registration $cli.FullName $ExpectedSha256
        if ($upgradeExit -eq 3010) {
            Write-Warning 'Windows Installer requires a reboot. The existing automatic service will start when Windows restarts.'
            exit 3010
        }
        if ($pendingUpgrade.phase -eq 'installed') {
            Write-Host 'The previously completed Dockpipe Boot Worker upgrade was recovered.'
        } else {
            Write-Host 'The previous Dockpipe Boot Worker installation was recovered. Drain any running workflows before retrying the upgrade.'
        }
        return
    }
    if (-not $registration -or $registration.StartMode -ne 'Auto') {
        throw 'The Dockpipe boot service must use Automatic startup before a fresh upgrade. Inspect any interrupted installation first.'
    }

    $stage = New-Item -ItemType Directory -Path (Join-Path $programFiles ('.DockpipeWorkerUpgrade-' + [guid]::NewGuid().ToString('N')))
    $packagePath = Join-Path $stage.FullName 'boot-worker.msi'
    Copy-Item -LiteralPath $source.FullName -Destination $packagePath
    $stagedHash = (Get-FileHash -LiteralPath $packagePath -Algorithm SHA256).Hash
    if ($stagedHash -ine $ExpectedSha256) {
        throw 'The staged MSI does not match the independently verified Dockpipe artifact digest.'
    }

    $upgrade = Get-MsiUpgrade -Installer $installer -PackagePath $packagePath
    $upgradeExit = Update-WorkerPackage -Installer $installer -Upgrade $upgrade -Registration $registration `
        -PackagePath $packagePath -InstalledCli $cli.FullName -InstallerExit ([ref]$installerExit) -PackageHash $stagedHash
} finally {
    try {
        if ($installer) {
            $null = [Runtime.InteropServices.Marshal]::FinalReleaseComObject($installer)
        }
        if ($stage -and $null -ne $installerExit -and $installerExit -ne 3010) {
            if ($packagePath) {
                [IO.File]::Delete($packagePath)
            }
            [IO.Directory]::Delete($stage.FullName)
        } elseif ($stage) {
            Write-Warning "Retained the staged package at $($stage.FullName) for Windows Installer."
        }
    } finally {
        if ($ownsSetupLock) {
            $setupLock.ReleaseMutex()
        }
        $setupLock.Dispose()
    }
}

if ($upgradeExit -eq 3010) {
    Write-Warning 'Windows Installer requires a reboot. The existing automatic service will start when Windows restarts.'
    exit 3010
}
Write-Host 'Dockpipe Boot Worker was upgraded with the existing account and pairing.'
