# SPDX-License-Identifier: Apache-2.0
# Build tools in this job. Release builds always consume the independently pinned bundle.
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
if ($env:GITHUB_EVENT_NAME -ne 'pull_request' -or !($IsWindows -or $IsMacOS)) {
    throw 'Source qualification requires a native Windows or macOS pull request worker.'
}

function Digest([string] $Path) {
    return (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant()
}

$work = (Join-Path $env:DOCKPIPE_CI_SCRATCH 'display-source').Replace('\','/')
$source = "$work/pipelang"
$sdk = "$work/sdk"
$link = "$work/link"
$native = "$work/native"
$project = "$PSScriptRoot/producer".Replace('\','/')
$revision = '9fd70ebeb13a413adcaf742f75301d8e6ba29fea'
New-Item -ItemType Directory $work, $native, "$work/zlib" | Out-Null
git init --quiet $source
Set-Location $source
git fetch --no-tags --depth 1 https://github.com/Dockpipe-Industries/pipelang.git $revision
git -c core.autocrlf=false checkout --quiet --detach $revision
if ((git rev-parse HEAD) -cne $revision) { throw 'PipeLang revision mismatch' }

# Reuse the downstream CLI recipe and the public SDK checkout's executable lock.
$recipe = 'f4dd4073440988b53fa8971c44c3adc461f00adb'
curl --disable --proto '=https' --fail --silent --show-error --max-time 120 --max-filesize 65536 `
    --output "$work/cli.cmake" "https://raw.githubusercontent.com/Dockpipe-Industries/dockpipe/$recipe/.github/actions/locked-cli/build.cmake"
if ((Digest "$work/cli.cmake") -cne '75a34691552faa81feaa80d0312ae2b86b0871f3ef39fee92c3f99562a12b711') {
    throw 'Unexpected DockPipe bootstrap recipe'
}
cmake -P "$work/cli.cmake"

$modules = "$source/modules"
$lock = Get-Content -Raw "$project/dependencies.json" | ConvertFrom-Json
if ((Digest "$modules/archives/library/library.json") -cne $lock.descriptor_sha256 -or
    (Digest "$modules/platform/native-binding/PhysicalFiles.hpp") -cne $lock.native.physical_files_sha256 -or
    (Digest "$modules/archives/native-binding/Gzip.cpp") -cne $lock.native.gzip_sha256) {
    throw 'Display archive dependencies changed'
}
curl --disable --proto '=https' --proto-redir '=https' --location --fail --silent --show-error `
    --max-time 120 --max-filesize 3000000 --output "$work/zlib.tar.gz" `
    https://github.com/madler/zlib/releases/download/v1.3.1/zlib-1.3.1.tar.gz
if ((Digest "$work/zlib.tar.gz") -cne $lock.native.zlib.sha256) { throw 'Unexpected zlib source' }
tar -xf "$work/zlib.tar.gz" -C "$work/zlib" --strip-components=1

$cmake = 'cmake'
$options = @('-DCMAKE_BUILD_TYPE=Release', '-DPIPELANG_BUILD_NATIVE_OBJECT_PROOF=ON')
$extra = @()
$suffix = ''
if ($IsWindows) {
    . "$source/workflows/build/assets/scripts/windows-common.ps1"
    $tools = Get-WindowsTools "$work/tools"
    $cmake = $tools.cmake
    $cxx = $tools.cxx.Replace('\','/')
    $bin = Split-Path $cxx
    $cc = "$bin/x86_64-w64-mingw32-clang.exe"
    $ar = "$bin/llvm-ar.exe"
    $options += @('-G','Ninja',"-DCMAKE_C_COMPILER:FILEPATH=$cc",
        "-DCMAKE_CXX_COMPILER:FILEPATH=$cxx","-DCMAKE_RC_COMPILER:FILEPATH=$($tools.rc.Replace('\','/'))",
        "-DCMAKE_MAKE_PROGRAM:FILEPATH=$($tools.ninja.Replace('\','/'))")
    $target = 'windows-x64'
    $suffix = '.exe'
    $crypto = 'C:/msys64/ucrt64'
    $llc = "$crypto/bin/llc.exe"
    $linker = "$bin/ld.lld.exe"
} else {
    # The host compiler uses floating-point from_chars from macOS 26.
    $options += '-DCMAKE_OSX_DEPLOYMENT_TARGET=26.0'
    $target = if ($env:RUNNER_ARCH -eq 'ARM64') { 'macos-arm64' } else { 'macos-x64' }
    $cc = 'clang'
    $cxx = 'clang++'
    $ar = 'ar'
    $crypto = brew --prefix openssl@3
    $llc = "$(brew --prefix llvm)/bin/llc"
    $linker = xcrun -f ld
    $extra = @('--macos-deployment-target','26.0','--dsymutil',(xcrun -f dsymutil),'--macos-sysroot',(xcrun --show-sdk-path),
        '--macos-sdk-version',(xcrun --show-sdk-version))
}
& $cmake -S sdk/pipeview/model -B "$work/build" @options
& $cmake --build "$work/build" --parallel 3
& $cmake --install "$work/build" --prefix $sdk
$tool = "$sdk/bin/pipelang-sdk-tool$suffix"
$manifest = "$sdk/share/pipelang-model/sdk-manifest.json"
$pin = Digest $manifest
& $tool verify --prefix $sdk --manifest $manifest --sha256 $pin
$runtime = "$sdk/share/pipelang-model/native-application"
if ($IsWindows) {
    New-Item -ItemType Directory "$link/link" | Out-Null
    Copy-Item "$runtime/pipelang-objectc.exe" "$link/pipelang-objectc.exe"
    Copy-Item "$runtime/libpipelang_native_app_runtime.a" "$link/link/"
    $inputs = @('crt2.o','crtbegin.o','crtend.o','libc++.a','libmingw32.a','libunwind.a',
        'libmoldname.a','libmingwex.a','libmsvcrt.a','libpthread.a','libadvapi32.a',
        'libshell32.a','libuser32.a','libkernel32.a','libws2_32.a','libntdll.a','libcrypt32.a')
    foreach ($item in $inputs) {
        $path = & $cxx "-print-file-name=$item"
        if (![IO.Path]::IsPathFullyQualified($path)) { throw "Missing runtime input $item" }
        Copy-Item -LiteralPath $path "$link/link/"
    }
    $resource = & $cxx -print-resource-dir
    Copy-Item "$resource/lib/windows/libclang_rt.builtins-x86_64.a" "$link/link/"
    & $tool manifest --prefix $link --manifest "$link/link-sdk.json" --roots pipelang-objectc.exe link
} else {
    bash workflows/native.debug/assets/scripts/stage-macos-link-sdk.sh "$runtime/libpipelang_native_app_runtime.a" $tool $link
}

Set-Location $native
$zlib = @('adler32','crc32','deflate','trees','zutil','inflate','inftrees','inffast')
$zSources = foreach ($unit in $zlib) { "$work/zlib/$unit.c" }
$zObjects = foreach ($unit in $zlib) { "$unit.o" }
& $cc -O2 -c "-I$work/zlib" @zSources
& $cxx -std=c++20 -O2 -Wall -Wextra -Werror -c "-I$work/zlib" "-I$sdk/include" "-I$crypto/include" `
    "$modules/archives/native-binding/Gzip.cpp" "$modules/archives/native-binding/Codec.cpp" `
    "$modules/platform/native-binding/Platform.cpp" "$modules/file-streams/native-binding/FileRange.cpp" `
    "$modules/crypto-stream/native-binding/OpenSsl.cpp"
& $ar rcs libArchive.a Gzip.o Codec.o @zObjects
foreach ($unit in @('Platform','FileRange','OpenSsl')) {
    & $ar rcs "lib$unit.a" "$unit.o"
}
Copy-Item "$crypto/lib/libcrypto.a" .
$profile = Get-Content -Raw "$source/workflows/build/assets/archive-tools.json" | ConvertFrom-Json -AsHashtable
$profile.target = $target
if ($IsWindows) {
    # The UCRT OpenSSL provider uses the system random number generator.
    $bcrypt = & $cxx "-print-file-name=libbcrypt.a"
    if (![IO.Path]::IsPathFullyQualified($bcrypt)) { throw "Missing Windows BCrypt import library" }
    Copy-Item -LiteralPath $bcrypt -Destination .
    $profile.archives += @{ path = "libbcrypt.a"; operations = @() }
}
foreach ($archive in $profile.archives) {
    $archive.sha256 = Digest $archive.path
}
$profile | ConvertTo-Json -Depth 12 | Set-Content host.json -Encoding utf8NoBOM
$refs = Get-Content -Raw "$PSScriptRoot/../../shared/cli-candidate/libraries.json" | ConvertFrom-Json
foreach ($library in $refs.libraries) {
    if ($library.PSObject.Properties['sdk_library']) {
        $library.sdk_manifest_sha256 = $pin
    } elseif ($library.root -eq 'archives' -and $library.sha256 -ceq $lock.descriptor_sha256) {
        $library.root = "$modules/archives/library"
    } else {
        throw 'Unexpected Display producer dependency'
    }
}
$refs | ConvertTo-Json -Depth 8 | Set-Content references.json -Encoding utf8NoBOM
$output = "$work/Display$suffix"
& "$sdk/bin/pipelang$suffix" build --project-root $project --project-entry Display.pipe `
    --entry Dockpipe.Candidate.Display.Run --resource-budget "$project/budget.json" `
    --source-libraries "$native/references.json" --sdk-prefix $sdk --sdk-manifest $manifest `
    --sdk-manifest-sha256 $pin --target $target --profile release --llc $llc @extra --linker $linker `
    --link-sdk $link --link-sdk-sha256 (Digest "$link/link-sdk.json") `
    --native-dependencies "$native/host.json" --native-dependencies-sha256 (Digest 'host.json') --output $output
"DISPLAY_CLI=$env:RUNNER_TEMP/dockpipe/dockpipe$suffix" >> $env:GITHUB_ENV
"DISPLAY_PRODUCER_BIN=$output" >> $env:GITHUB_ENV
"DISPLAY_PRODUCER_SHA256=$(Digest $output)" >> $env:GITHUB_ENV
