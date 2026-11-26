# Read-only qualification of the process that accepted this broker workflow.
$ErrorActionPreference = 'Stop'

function Get-AccountSid {
    param([string]$Account)

    if ($Account.StartsWith('.\')) {
        $Account = "$([Environment]::MachineName)\$($Account.Substring(2))"
    }
    return [Security.Principal.NTAccount]::new($Account).Translate([Security.Principal.SecurityIdentifier]).Value
}

function Get-SidFingerprint {
    param([string]$Sid)

    $hash = [Security.Cryptography.SHA256]::Create()
    try {
        return [BitConverter]::ToString($hash.ComputeHash([Text.Encoding]::UTF8.GetBytes($Sid))).Replace('-', '').ToLowerInvariant()
    } finally {
        $hash.Dispose()
    }
}

function Find-WorkerAncestor {
    param([int]$StartingPid, [int]$ServicePid)

    $process = Get-CimInstance -ClassName Win32_Process -Filter "ProcessId = $StartingPid"
    for ($depth = 0; $depth -lt 16 -and $process; $depth++) {
        if ($process.ProcessId -eq $ServicePid) {
            return $process
        }
        if ($process.ParentProcessId -eq 0 -or $process.ParentProcessId -eq $process.ProcessId) {
            break
        }
        $parent = Get-CimInstance -ClassName Win32_Process -Filter "ProcessId = $($process.ParentProcessId)"
        if (-not $parent -or $parent.CreationDate -gt $process.CreationDate) {
            break
        }
        $process = $parent
    }
    throw 'The registered Dockpipe service is not an ancestor of this workflow.'
}

$service = Get-CimInstance -ClassName Win32_Service -Filter "Name = 'DockpipeWorker'"
if (-not $service -or $service.State -ne 'Running' -or $service.StartMode -ne 'Auto' -or $service.ProcessId -eq 0) {
    throw 'The automatic Dockpipe Worker service is not running.'
}

$cli = Join-Path ([Environment]::GetFolderPath('ProgramFiles')) 'Dockpipe Worker\dockpipe.exe'
$ancestor = Find-WorkerAncestor -StartingPid $PID -ServicePid $service.ProcessId
if ($ancestor.SessionId -ne 0 -or $ancestor.ExecutablePath -ine $cli -or (Get-Process -Id $PID).SessionId -ne 0) {
    throw 'The workflow did not run under the installed boot worker in Windows session 0.'
}

$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
try {
    $accountSid = $identity.User.Value
    if ($accountSid -ne (Get-AccountSid $service.StartName)) {
        throw 'The workflow account differs from the registered boot-worker account.'
    }
} finally {
    $identity.Dispose()
}

$os = Get-CimInstance -ClassName Win32_OperatingSystem -Property LastBootUpTime
$console = Get-CimInstance -ClassName Win32_ComputerSystem -Property UserName
if ($console.UserName) {
    throw 'A user was signed in at the console during the boot proof.'
}

$receipt = [ordered]@{
    schema = 'dockpipe.windows-boot-worker-proof/v1'
    boot_utc = $os.LastBootUpTime.ToUniversalTime().ToString('o')
    worker_started_utc = $ancestor.CreationDate.ToUniversalTime().ToString('o')
    observed_utc = [DateTime]::UtcNow.ToString('o')
    session_id = 0
    service_pid = $service.ProcessId
    service_account_sha256 = Get-SidFingerprint $accountSid
    executable_sha256 = (Get-FileHash -LiteralPath $cli -Algorithm SHA256).Hash.ToLowerInvariant()
}
$path = Join-Path (Get-Location).Path 'boot-worker-proof.json'
[IO.File]::WriteAllText($path, ($receipt | ConvertTo-Json -Compress), [Text.UTF8Encoding]::new($false))
Write-Output 'Windows boot worker accepted and ran the workflow in session 0.'
