#!/usr/bin/env bash
set -euo pipefail

output="${1:?path to the policy executable}"
[[ "$output" == /* ]] || { echo 'Expected an absolute output path' >&2; exit 1; }
scripts="$(cd "$(dirname "$0")" && pwd -P)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cd -P "$work"
work="$PWD"
project="$(cd "$scripts/../policy" && pwd -P)"

repository=https://github.com/Dockpipe-Industries/pipelang
tag=sdk-dev-9d003e4c4ea36d55d48b500a4dcb5667dbc9b394
archive=pipelang-sdk-macos-arm64.tar.gz
archive_hash=c687e37317935fdfb4befa836f939c20040f959b099dfa7afb986ee098bbab3e
# PipeLang.Signing 0.1.0, independently pinned until included in a stable SDK.
revision=a36017c238e55d2593d9a6e100029b626574ff2b
descriptor_hash=eac9c080551b2b5c528a403f6820679308f02e3d810fca4220a7228dfdaa15a7
library=https://raw.githubusercontent.com/Dockpipe-Industries/pipelang/$revision/sdk/libraries/signing

download() {
    curl --fail --silent --show-error --location --proto '=https' --retry 3 --output "$2" "$1"
}

download "$repository/releases/download/$tag/$archive" "$archive"
echo "$archive_hash  $archive" | shasum -a 256 -c -
tar -xzf "$archive"
model="$work/sdk/share/pipelang-model"
manifest="$model/sdk-manifest.json"
digest="$(shasum -a 256 "$manifest" | cut -d ' ' -f 1)"
"$work/sdk/bin/pipelang-sdk-tool" verify --prefix "$work/sdk" --manifest "$manifest" --sha256 "$digest"

mkdir -p signing/src
download "$library/library.json" signing/library.json
echo "$descriptor_hash  signing/library.json" | shasum -a 256 -c -
for source in DeveloperId.pipe Notarization.pipe; do
    download "$library/src/$source" "signing/src/$source"
done

# objectc verifies each source hash against the pinned descriptor before compilation.
jq -n --arg root "$work/signing" --arg hash "$descriptor_hash" '{
    protocol: "pipelang.source-library-references.v1",
    libraries: [{root: $root, descriptor: "library.json", sha256: $hash}]
}' > references.json

native="$model/native-application"
"$native/pipelang-objectc" --runtime --profile release --target host \
    --llc "$scripts/apple-object-driver.sh" --entry Dockpipe.Signing.Entry.Run \
    --project-root "$project" --project-entry Entry.pipe \
    --source-libraries "$work/references.json" --output "$work/policy.o"
/usr/bin/clang++ -std=c++20 policy.o "$native/libpipelang_native_app_runtime.a" -pthread -o policy
./policy "$work/check" test
install -m 755 policy "$output"
