# Keep the compiler launcher local to this qualification job.
$version = '4.14.4'
$package = "ccache-$version-windows-x86_64"
$expectedDigest = 'e3084bd3660319dd27d561edb95e33a926b11ca1617985ea50ed8a2ec24fe80e'
$archive = Join-Path $env:RUNNER_TEMP "$package.zip"
$url = "https://github.com/ccache/ccache/releases/download/v$version/$package.zip"

curl.exe --fail --silent --show-error --location --proto '=https' --proto-redir '=https' `
    --connect-timeout 10 --max-time 30 --max-filesize 16777216 --output $archive $url
if ($LASTEXITCODE -ne 0) {
    Write-Warning 'ccache download unavailable. Continuing with an uncached native build.'
    return
}

$digest = Get-FileHash -LiteralPath $archive -Algorithm SHA256
if ($digest.Hash -ne $expectedDigest) {
    throw 'Windows ccache archive checksum mismatch.'
}

$tools = Join-Path $env:RUNNER_TEMP 'compiler-tools'
Expand-Archive -LiteralPath $archive -DestinationPath $tools
$launcher = Join-Path $tools "$package/ccache.exe"
$env:CCACHE_DIR = Join-Path $env:RUNNER_TEMP 'ccache'
$env:CCACHE_MAXSIZE = '512M'
$env:CCACHE_COMPILERCHECK = 'content'
# Ninja already requests MSVC include dependencies. Avoid a second preprocessor pass on misses.
$env:CCACHE_DEPEND = 'true'
& $launcher --zero-stats
if ($LASTEXITCODE -ne 0) {
    throw 'Could not initialize Windows compiler cache.'
}

$env:CMAKE_CXX_COMPILER_LAUNCHER = $launcher.Replace('\', '/')
