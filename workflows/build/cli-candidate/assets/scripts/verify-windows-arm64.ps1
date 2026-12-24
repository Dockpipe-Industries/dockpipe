# SPDX-License-Identifier: Apache-2.0
param(
    [Parameter(Mandatory)][string]$Directory,
    [Parameter(Mandatory)][string]$Revision
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

function Test-CandidateFile([string]$Path, [long]$Size, [string]$Digest) {
    $item = Get-Item -LiteralPath $Path
    if ($Size -le 0 -or $item.Length -ne $Size -or
        (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash -ne $Digest) {
        throw "Candidate identity mismatch for $Path"
    }
}

if ([Runtime.InteropServices.RuntimeInformation]::OSArchitecture -ne 'Arm64' -or
    -not $IsWindows) {
    throw 'The CLI must execute on Windows ARM64'
}

$receipt = Get-Content -Raw -LiteralPath (Join-Path $Directory 'cli-candidate.json') | ConvertFrom-Json
if ($receipt.source_sha -cne $Revision -or $Revision -cnotmatch '^[a-f0-9]{40}$') {
    throw 'Unexpected candidate revision'
}

$asset = $receipt.artifacts.'windows/arm64'
$name = "dockpipe_$($receipt.version)_windows_arm64.zip"
if ($asset.name -cne $name -or $name -notmatch '^dockpipe_[a-z0-9.-]+_windows_arm64\.zip$' -or
    $asset.executable -cne 'dockpipe.exe') {
    throw 'Unexpected Windows ARM64 payload'
}

$archive = Join-Path $Directory $name
Test-CandidateFile $archive $asset.size_bytes $asset.sha256
$binary = Join-Path $Directory 'dockpipe.exe'
$zip = [IO.Compression.ZipFile]::OpenRead($archive)
try {
    if ($zip.Entries.Count -ne 1 -or $zip.Entries[0].FullName -cne 'dockpipe.exe' -or
        $zip.Entries[0].Length -ne $asset.executable_size_bytes -or $zip.Entries[0].Length -gt 67108864) {
        throw 'Expected one bounded executable in the Windows ARM64 archive'
    }
    [IO.Compression.ZipFileExtensions]::ExtractToFile($zip.Entries[0], $binary)
} finally {
    $zip.Dispose()
}

Test-CandidateFile $binary $asset.executable_size_bytes $asset.executable_sha256
$reader = [IO.BinaryReader]::new([IO.File]::OpenRead($binary))
try {
    if ($reader.ReadUInt16() -ne 0x5a4d) {
        throw 'Missing DOS signature'
    }
    $reader.BaseStream.Position = 0x3c
    $offset = $reader.ReadUInt32()
    $reader.BaseStream.Position = $offset
    if ($reader.ReadUInt32() -ne 0x4550 -or $reader.ReadUInt16() -ne 0xaa64) {
        throw 'Expected a Windows ARM64 PE executable'
    }
} finally {
    $reader.Dispose()
}

$version = & $binary --version
if ($LASTEXITCODE -ne 0 -or $version -isnot [string] -or $version -cne $receipt.version) {
    throw 'The native CLI did not report the expected candidate version'
}
Write-Output "Verified native Windows ARM64 Dockpipe $version at $Revision"
