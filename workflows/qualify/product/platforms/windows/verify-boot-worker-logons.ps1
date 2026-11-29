# Verify the retained Security log after signing in, using the broker's result.
#Requires -RunAsAdministrator
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$ResultPath,
    [Parameter(Mandatory)][ValidatePattern('^[a-fA-F0-9]{64}$')][string]$ExpectedExecutableSHA256
)

$ErrorActionPreference = 'Stop'

function Test-BootLogonEvidence {
    param($Events, [string]$AccountFingerprint)

    $serviceLogon = $false
    $hash = [Security.Cryptography.SHA256]::Create()
    try {
        foreach ($event in $Events) {
            if ($event.Id -eq 1102) {
                throw 'The Windows Security log was cleared before the workflow observation.'
            }
            $data = @{}
            foreach ($item in ([xml]$event.ToXml()).Event.EventData.Data) {
                $data[$item.Name] = $item.'#text'
            }
            if ($event.Id -eq 4719) {
                if ($data.SubcategoryGuid -ieq '{0CCE9215-69AE-11D9-BED3-505054503030}') {
                    throw 'Windows changed its logon audit policy during the proof interval.'
                }
                continue
            }

            $sid = $data.TargetUserSid
            $type = $data.LogonType
            if ($sid -notmatch '^S-1-\d+(?:-\d+)+$' -or $type -notmatch '^\d+$') {
                throw 'A successful Windows logon record is missing its identity or logon type.'
            }
            # DWM and UMFD create Windows-managed sessions while the sign-in
            # screen is active. They are not operator logons.
            if ($type -in @('2', '7', '10', '11', '12', '13') -and
                $sid -notmatch '^S-1-5-(?:(?:18|19|20)$|(?:90|96)-)') {
                throw "Windows recorded an interactive logon before the workflow (record $($event.RecordId))."
            }
            if ($type -eq '5') {
                $fingerprint = [BitConverter]::ToString($hash.ComputeHash([Text.Encoding]::UTF8.GetBytes($sid))).Replace('-', '')
                if ($fingerprint -ieq $AccountFingerprint) {
                    $serviceLogon = $true
                }
            }
        }
    } finally {
        $hash.Dispose()
    }
    if (-not $serviceLogon) {
        throw 'The Security log does not contain the boot-worker account service logon.'
    }
}

$job = Get-Content -LiteralPath $ResultPath -Raw | ConvertFrom-Json
if ($job.status -ne 'success' -or $job.result.status -ne 'success' -or $job.result.os -ne 'windows' -or
    $job.result.exit_code -ne 0 -or -not $job.session -or $job.result_hash -notmatch '^[a-f0-9]{64}$') {
    throw 'Expected a completed Windows workflow result downloaded from the broker.'
}
$bytes = [Convert]::FromBase64String($job.result.artifacts.'boot-worker-proof.json')
$receipt = [Text.Encoding]::UTF8.GetString($bytes) | ConvertFrom-Json
if ($receipt.schema -ne 'dockpipe.windows-boot-worker-proof/v1' -or $receipt.session_id -ne 0 -or
    $receipt.service_account_sha256 -notmatch '^[a-f0-9]{64}$' -or
    $receipt.executable_sha256 -ine $ExpectedExecutableSHA256) {
    throw 'The broker receipt does not identify the expected Session 0 executable and account.'
}

$boot = ([DateTimeOffset]$receipt.boot_utc).UtcDateTime
$workerStarted = ([DateTimeOffset]$receipt.worker_started_utc).UtcDateTime
$started = ([DateTimeOffset]$job.result.started_at).UtcDateTime
$completed = ([DateTimeOffset]$job.result.finished_at).UtcDateTime
$observed = ([DateTimeOffset]$receipt.observed_utc).UtcDateTime
$actualBoot = (Get-CimInstance -ClassName Win32_OperatingSystem -Property LastBootUpTime).LastBootUpTime.ToUniversalTime()
if ($boot -ne $actualBoot -or $workerStarted -lt $boot -or $started -lt $workerStarted -or
    $observed -lt $started -or $completed -lt $observed -or $completed -gt [DateTime]::UtcNow) {
    throw 'The broker receipt does not describe a workflow from the current Windows boot.'
}

$oldest = Get-WinEvent -LogName Security -Oldest -MaxEvents 1
if ($oldest.TimeCreated.ToUniversalTime() -gt $boot) {
    # Older records can have later timestamps after the guest clock is corrected.
    # A retained Windows startup audit record covers this boot directly.
    $startup = @(Get-WinEvent -FilterHashtable @{
        LogName = 'Security'; ProviderName = 'Microsoft-Windows-Security-Auditing'
        Id = 4608; StartTime = $boot; EndTime = $workerStarted
    } -MaxEvents 2 -ErrorAction SilentlyContinue)
    if ($startup.Count -ne 1) {
        throw 'The retained Security log does not cover the start of this boot.'
    }
}
$events = @(Get-WinEvent -FilterHashtable @{
    LogName = 'Security'; Id = 4624, 4719, 1102; StartTime = $boot; EndTime = $completed
} -MaxEvents 1025)
if ($events.Count -gt 1024) {
    throw 'Too many Security records for the bounded boot proof. Submit the evidence workflow earlier in the next boot.'
}
Test-BootLogonEvidence -Events $events -AccountFingerprint $receipt.service_account_sha256
Write-Output 'The boot-worker workflow completed in session 0 before the first interactive sign-in.'
