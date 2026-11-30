# Exercise the boot qualification's audit decisions without opening a Security log.
$ErrorActionPreference = 'Stop'
$source = Join-Path $PSScriptRoot 'verify-boot-worker-logons.ps1'
$tokens = $null
$errors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile($source, [ref]$tokens, [ref]$errors)
if ($errors.Count -ne 0) { throw ($errors | Out-String) }
$check = $ast.Find({
    param($node)
    $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Test-BootLogonEvidence'
}, $true)
$verify = [scriptblock]::Create($check.Body.Extent.Text.TrimStart('{').TrimEnd('}'))

function New-LogonRecord {
    param([int]$Id, [string]$Sid, [string]$Type, [string]$Subcategory)

    $event = [pscustomobject]@{
        Id = $Id
        RecordId = 1
        Xml = "<Event><EventData><Data Name='TargetUserSid'>$Sid</Data><Data Name='LogonType'>$Type</Data><Data Name='SubcategoryGuid'>$Subcategory</Data></EventData></Event>"
    }
    $event | Add-Member -MemberType ScriptMethod -Name ToXml -Value { return $this.Xml }
    return $event
}

function Assert-AuditFailure {
    param([array]$Events, [string]$Message)

    try {
        & $verify -Events $Events -AccountFingerprint $fingerprint
    } catch {
        if (-not $_.Exception.Message.Contains($Message)) { throw }
        return
    }
    throw "Expected boot verification to reject: $Message"
}

$account = 'S-1-5-21-1-2-3-1001'
$sha = [Security.Cryptography.SHA256]::Create()
try {
    $fingerprint = [BitConverter]::ToString($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($account))).Replace('-', '')
} finally {
    $sha.Dispose()
}
$service = New-LogonRecord -Id 4624 -Sid $account -Type '5'
$desktopManager = New-LogonRecord -Id 4624 -Sid 'S-1-5-90-0-1' -Type '2'
& $verify -Events @($service, $desktopManager) -AccountFingerprint $fingerprint

foreach ($type in @('2', '7', '10', '11', '12', '13')) {
    $user = New-LogonRecord -Id 4624 -Sid 'S-1-5-21-1-2-3-1002' -Type $type
    Assert-AuditFailure -Events @($service, $user) -Message 'interactive logon before the workflow'
}
Assert-AuditFailure -Events @($desktopManager) -Message 'does not contain the boot-worker account service logon'
Assert-AuditFailure -Events @($service, (New-LogonRecord -Id 1102)) -Message 'Security log was cleared'
$policy = New-LogonRecord -Id 4719 -Subcategory '{0CCE9215-69AE-11D9-BED3-505054503030}'
Assert-AuditFailure -Events @($service, $policy) -Message 'changed its logon audit policy'

$verifyResult = [scriptblock]::Create(($ast.Extent.Text -replace '(?im)^#Requires -RunAsAdministrator\r?\n', ''))
$boot = ([DateTimeOffset]'2026-11-25T15:00:00Z').UtcDateTime
$observed = $boot.AddSeconds(40)
$completed = $boot.AddSeconds(42)
$digest = 'a' * 64
$receipt = @{
    schema = 'dockpipe.windows-boot-worker-proof/v1'
    boot_utc = $boot.ToString('o')
    worker_started_utc = $boot.AddSeconds(5).ToString('o')
    observed_utc = $observed.ToString('o')
    session_id = 0
    service_account_sha256 = $fingerprint
    executable_sha256 = $digest
}
$job = @{
    status = 'success'; session = 'fixture'; result_hash = 'b' * 64
    result = @{
        status = 'success'; os = 'windows'; exit_code = 0
        started_at = $boot.AddSeconds(38).ToString('o'); finished_at = $completed.ToString('o')
        artifacts = @{ 'boot-worker-proof.json' = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes(($receipt | ConvertTo-Json))) }
    }
}

function Get-CimInstance {
    param($ClassName, $Property)
    return @{ LastBootUpTime = $boot }
}

function Get-WinEvent {
    param($LogName, $MaxEvents, $FilterHashtable, $FilterXPath)

    if ($FilterHashtable.Id -eq 4608) {
        return @{ TimeCreated = $boot.AddSeconds(1); RecordId = 12 }
    }
    if ($FilterXPath) {
        if ($FilterXPath -notmatch 'EventRecordID > 12') { throw 'Clock query must start after the boot record.' }
        return $clockEvents
    }
    if ($FilterHashtable.EndTime -ne $completed) { throw 'Audit query must cover workflow completion.' }
    $events | Where-Object { $_.TimeCreated -le $FilterHashtable.EndTime }
}

$resultFile = New-TemporaryFile
try {
    $job | ConvertTo-Json -Depth 6 | Set-Content -LiteralPath $resultFile.FullName
    $service | Add-Member -NotePropertyName TimeCreated -NotePropertyValue $boot.AddSeconds(5)
    $events = @($service)
    $clockEvents = @()
    & $verifyResult -ResultPath $resultFile.FullName -ExpectedExecutableSHA256 $digest

    $earlySignIn = New-LogonRecord -Id 4624 -Sid 'S-1-5-21-1-2-3-1002' -Type '2'
    $earlySignIn | Add-Member -NotePropertyName TimeCreated -NotePropertyValue $observed.AddSeconds(1)
    $events += $earlySignIn
    $rejected = $false
    try {
        & $verifyResult -ResultPath $resultFile.FullName -ExpectedExecutableSHA256 $digest
    } catch {
        if (-not $_.Exception.Message.Contains('interactive logon before the workflow')) { throw }
        $rejected = $true
    }
    if (-not $rejected) { throw 'The audit accepted a sign-in between observation and completion.' }

    # A clock correction could otherwise hide the interactive event from the time filter.
    $earlySignIn.TimeCreated = $completed.AddSeconds(10)
    $rewind = New-LogonRecord -Id 4616
    $rewind.Xml = "<Event><EventData><Data Name='PreviousTime'>$($completed.AddSeconds(11).ToString('o'))</Data><Data Name='NewTime'>$($observed.ToString('o'))</Data></EventData></Event>"
    $clockEvents = @($rewind)
    $rejected = $false
    try {
        & $verifyResult -ResultPath $resultFile.FullName -ExpectedExecutableSHA256 $digest
    } catch {
        if (-not $_.Exception.Message.Contains('clock moved backward')) { throw }
        $rejected = $true
    }
    if (-not $rejected) { throw 'The audit accepted boot evidence across a backward clock correction.' }
} finally {
    Remove-Item -LiteralPath $resultFile.FullName
}

Write-Host 'Boot-worker logon qualification fixtures passed.'
