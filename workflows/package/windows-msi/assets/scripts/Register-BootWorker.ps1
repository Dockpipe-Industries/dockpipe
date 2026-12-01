# Register the installed Dockpipe CLI for the standard account that owns its pairing.
#Requires -RunAsAdministrator
[CmdletBinding(SupportsShouldProcess, ConfirmImpact = 'High')]
param(
    [Parameter(Mandatory)][string]$StateDirectory,
    [PSCredential]$Credential
)

$ErrorActionPreference = 'Stop'
$serviceName = 'DockpipeWorker'
$setupRegistry = 'HKLM:\SOFTWARE\DockpipeBootWorkerSetup'

function Get-AccountSid {
    param([string]$Account)

    if ($Account -match '^S-1-\d+(?:-\d+)+$') {
        return [Security.Principal.SecurityIdentifier]::new($Account).Value
    }
    if ($Account.StartsWith('.\')) {
        $Account = "$env:COMPUTERNAME\$($Account.Substring(2))"
    }
    return [Security.Principal.NTAccount]::new($Account).Translate([Security.Principal.SecurityIdentifier]).Value
}

function Get-WorkerTask {
    param([string]$State, [string]$AccountSid)

    $sha = [Security.Cryptography.SHA256]::Create()
    try {
        $digest = $sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($State))
        $suffix = [BitConverter]::ToString($digest, 0, 6).Replace('-', '').ToLowerInvariant()
    } finally {
        $sha.Dispose()
    }

    $scheduler = New-Object -ComObject 'Schedule.Service'
    $null = $scheduler.Connect()
    $folder = $scheduler.GetFolder('\')
    try {
        $task = $folder.GetTask("com.dockpipe.remote.worker.$suffix")
    } catch {
        for ($exception = $_.Exception; $null -ne $exception; $exception = $exception.InnerException) {
            if (('{0:X8}' -f $exception.HResult) -eq '80070002') {
                return
            }
        }
        throw
    }

    $actions = $task.Definition.Actions
    if ($actions.Count -ne 1 -or (Get-AccountSid $task.Definition.Principal.UserId) -ne $AccountSid) {
        throw 'The existing task belongs to a different account or has an unexpected action.'
    }
    $action = $actions.Item(1)
    $pattern = '^--cli (?:"(?<cli>[^"\r\n]+)"|(?<cli>[^"\s]+)) --state (?:"(?<state>[^"\r\n]+)"|(?<state>[^"\s]+))$'
    $arguments = [regex]::Match($action.Arguments, $pattern)
    $cli = $arguments.Groups['cli'].Value
    if ($action.Type -ne 0 -or -not $arguments.Success -or
        $arguments.Groups['state'].Value -cne $State -or
        $action.Path -notmatch '^[a-zA-Z]:[\\/]' -or $cli -notmatch '^[a-zA-Z]:[\\/]' -or
        [IO.Path]::GetFileName($action.Path) -ine 'dockpipe-worker.exe' -or
        [IO.Path]::GetFileName($cli) -ine 'dockpipe.exe' -or
        [IO.Path]::GetDirectoryName($action.Path) -ine [IO.Path]::GetDirectoryName($cli)) {
        throw 'The existing task does not match the Dockpipe worker for this state directory.'
    }
    return $task
}

function Wait-BootWorkerStatus {
    param([string]$Status)

    $controller = Get-Service -Name $serviceName
    try {
        $controller.WaitForStatus($Status, [TimeSpan]::FromSeconds(30))
    } finally {
        $controller.Dispose()
    }
}

function Register-BootWorker {
    param([string]$Command, [PSCredential]$Account, $LegacyTask, $PendingSetup, $ExistingService, [string]$Journal)

    $ownsService = $null -ne $ExistingService
    $restoreTask = if ($PendingSetup) { $PendingSetup.task_enabled } else { $LegacyTask -and $LegacyTask.Enabled }
    $restartTask = if ($PendingSetup) { $PendingSetup.task_running } else { $LegacyTask -and $LegacyTask.GetInstances(0).Count -gt 0 }
    try {
        if (-not $PendingSetup -and $LegacyTask -and -not $LegacyTask.Enabled -and $restartTask) {
            throw 'The scheduled worker is disabled but still running. Stop that instance before migration.'
        }

        # Keep automatic startup disarmed until the service owns the worker lock.
        if (-not $ownsService) {
            New-Service -Name $serviceName -DisplayName 'Dockpipe Worker' `
                -BinaryPathName $Command -Credential $Account -StartupType Manual | Out-Null
            $ownsService = $true
        }

        if ($LegacyTask) {
            $LegacyTask.Enabled = $false
            if ($LegacyTask.GetInstances(0).Count -gt 0) {
                if ($PendingSetup -and -not $PendingSetup.task_running) {
                    $PendingSetup.task_running = $true
                    Set-ItemProperty -LiteralPath $Journal -Name PendingSetup `
                        -Value ($PendingSetup | ConvertTo-Json -Compress)
                }
                $restartTask = $true
                $null = $LegacyTask.Stop(0)
                $deadline = [DateTime]::UtcNow.AddSeconds(30)
                while ($LegacyTask.GetInstances(0).Count -gt 0) {
                    if ([DateTime]::UtcNow -ge $deadline) {
                        throw 'The scheduled worker did not stop within 30 seconds.'
                    }
                    Start-Sleep -Milliseconds 250
                }
            }
        }

        try {
            if ($ExistingService.StartMode -eq 'Disabled') {
                Set-Service -Name $serviceName -StartupType Manual
            }
            if ($ExistingService.State -ne 'Running') {
                Start-Service -Name $serviceName
            }
            Wait-BootWorkerStatus -Status Running
        } catch {
            $startupFailure = $_
            for ($cause = $startupFailure.Exception; $null -ne $cause; $cause = $cause.InnerException) {
                if ($cause -is [ComponentModel.Win32Exception] -and $cause.NativeErrorCode -eq 1069) {
                    throw 'Windows could not sign in the Dockpipe Worker service account (1069). Verify its password and the Log on as a service right. Check Service Control Manager in the Windows System log.'
                }
            }
            throw "Dockpipe Worker failed to start. Check Service Control Manager in the Windows System log and DockpipeWorker in the Application log. $($startupFailure.Exception.Message)"
        }

        Set-Service -Name $serviceName -StartupType Automatic
        $registered = Get-CimInstance -ClassName Win32_Service -Filter "Name = '$serviceName'"
        if ($registered.PathName -cne $Command -or $registered.StartMode -ne 'Auto' -or
            $registered.State -ne 'Running' -or (Get-AccountSid $registered.StartName) -ne (Get-AccountSid $Account.UserName)) {
            throw 'Windows did not confirm the expected running boot service and account.'
        }
        Write-Host 'Dockpipe Worker owns the pairing state and is set to start at boot.'
        Write-Host 'Verify a workflow result from the broker before relying on the new service.'
    } catch {
        $failure = $_
        if ($ownsService) {
            try {
                Set-Service -Name $serviceName -StartupType Disabled
                $registered = Get-CimInstance -ClassName Win32_Service -Filter "Name = '$serviceName'"
                if ($registered.State -ne 'Stopped') {
                    Stop-Service -Name $serviceName
                    Wait-BootWorkerStatus -Status Stopped
                }
                $removed = Invoke-CimMethod -InputObject $registered -MethodName Delete
                if ($removed.ReturnValue -ne 0) {
                    throw "Windows service removal returned code $($removed.ReturnValue)."
                }
            } catch {
                throw "Boot worker setup failed. The service could not be safely removed. The scheduled worker was left in its current state. $($failure.Exception.Message) $($_.Exception.Message)"
            }
        }
        if ($restoreTask) {
            $LegacyTask.Enabled = $true
            if ($restartTask -and $LegacyTask.GetInstances(0).Count -eq 0) {
                $null = $LegacyTask.Run($null)
            }
        }
        if ($Journal -and ($ownsService -or -not (Get-CimInstance -ClassName Win32_Service -Filter "Name = '$serviceName'"))) {
            Remove-ItemProperty -LiteralPath $Journal -Name PendingSetup
        }
        throw $failure
    }
    if ($Journal) {
        Remove-ItemProperty -LiteralPath $Journal -Name PendingSetup
    }
}

$installedFolder = Join-Path ([Environment]::GetFolderPath('ProgramFiles')) 'Dockpipe Worker'
if ($PSScriptRoot -ine $installedFolder) {
    throw 'Run this script from the installed Dockpipe Worker folder in Program Files using 64-bit PowerShell.'
}
$installed = Get-Item -LiteralPath $installedFolder
$cli = Get-Item -LiteralPath (Join-Path $installedFolder 'dockpipe.exe')
if (($installed.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
    $cli.PSIsContainer -or ($cli.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
    throw 'The installed Dockpipe CLI must be a regular executable.'
}
if ($StateDirectory -notmatch '^[a-zA-Z]:[\\/]' -or $StateDirectory -match '[%"\r\n]') {
    throw 'Use the absolute local worker state directory reported by Dockpipe remote info.'
}
$state = [IO.Path]::GetFullPath($StateDirectory).TrimEnd('\')
if ($state.Length -le 2) {
    throw 'The worker state must be a private directory below the drive root.'
}

if (-not $PSCmdlet.ShouldProcess($state, 'Register the Dockpipe boot worker and retire its scheduled task')) {
    return
}
$remoteUsage = & $cli.FullName remote --help
if ($LASTEXITCODE -ne 0 -or -not ($remoteUsage -match '^\s+worker-service\s+--state\b')) {
    throw 'The installed Dockpipe CLI does not support the Windows boot worker. Install a CLI build that advertises remote worker-service before migrating.'
}

if (-not $Credential) {
    $Credential = Get-Credential -Message 'Enter the standard Windows account that owns this Dockpipe pairing.'
}
if (-not $Credential) {
    return
}
$accountSid = Get-AccountSid $Credential.UserName

$setupLock = [Threading.Mutex]::new($false, 'Global\DockpipeBootWorkerSetup')
$ownsSetupLock = $false
try {
    try {
        $ownsSetupLock = $setupLock.WaitOne(0)
    } catch [Threading.AbandonedMutexException] {
        $ownsSetupLock = $true
    }
    if (-not $ownsSetupLock) {
        throw 'Another Dockpipe boot-worker setup is in progress.'
    }
    $existingService = Get-CimInstance -ClassName Win32_Service -Filter "Name = '$serviceName'"
    $legacyTask = Get-WorkerTask -State $state -AccountSid $accountSid
    # The service validates the protected pairing under its own Windows account.
    $serviceCommand = '"{0}" remote worker-service --state "{1}"' -f $cli.FullName, $state
    $pending = $null
    if (Test-Path -LiteralPath $setupRegistry) {
        $saved = Get-ItemProperty -LiteralPath $setupRegistry
        if ($saved.PSObject.Properties.Name -contains 'PendingUpgrade') {
            throw 'A Dockpipe Worker upgrade is pending. Recover the upgrade before registering or recovering the service.'
        }
        if ($saved.PSObject.Properties.Name -contains 'PendingSetup') {
            $pending = $saved.PendingSetup | ConvertFrom-Json
        }
    }
    if ($pending) {
        if ($pending.version -ne 1 -or $pending.command -cne $serviceCommand -or $pending.account_sid -ne $accountSid -or
            $pending.has_task -isnot [bool] -or $pending.has_task -ne [bool]$legacyTask -or
            $pending.task_enabled -isnot [bool] -or $pending.task_running -isnot [bool] -or
            ($existingService -and ($existingService.PathName -cne $serviceCommand -or
                (Get-AccountSid $existingService.StartName) -ne $accountSid))) {
            throw 'An interrupted boot-worker setup belongs to a different service, account, state directory, or scheduled task.'
        }
    } elseif ($existingService) {
        throw 'Dockpipe Worker is already registered. Preserve the existing service account during upgrades.'
    }
    if (-not [Diagnostics.EventLog]::SourceExists($serviceName)) {
        New-EventLog -LogName Application -Source $serviceName
    } elseif ([Diagnostics.EventLog]::LogNameFromSourceName($serviceName, '.') -ne 'Application') {
        throw 'The DockpipeWorker event source belongs to a different event log.'
    }
    if (-not $pending) {
        $pending = @{
            version = 1
            command = $serviceCommand
            account_sid = $accountSid
            has_task = [bool]$legacyTask
            task_enabled = $legacyTask -and $legacyTask.Enabled
            task_running = $legacyTask -and $legacyTask.GetInstances(0).Count -gt 0
        }
        if (-not $pending.task_enabled -and $pending.task_running) {
            throw 'The scheduled worker is disabled but still running. Stop that instance before migration.'
        }
        if (-not (Test-Path -LiteralPath $setupRegistry)) {
            $null = New-Item -Path $setupRegistry
        }
        # Save the original task state before touching either startup mechanism.
        $null = New-ItemProperty -LiteralPath $setupRegistry -Name PendingSetup -PropertyType String `
            -Value ($pending | ConvertTo-Json -Compress)
    }
    Register-BootWorker -Command $serviceCommand -Account $Credential -LegacyTask $legacyTask `
        -PendingSetup $pending -ExistingService $existingService -Journal $setupRegistry
} finally {
    if ($ownsSetupLock) {
        $setupLock.ReleaseMutex()
    }
    $setupLock.Dispose()
}
