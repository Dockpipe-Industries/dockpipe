#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 3 || ( "$1" != iphoneos && "$1" != iphonesimulator ) ]]; then
    echo "Usage: bash build-ios.sh {iphoneos|iphonesimulator} /path/to/qt-cmake /path/to/build" >&2
    exit 2
fi

sdk=$1
qt_cmake=$2
build_directory=$3
if [[ "$(uname -s)" != Darwin || ! -x "$qt_cmake" ]]; then
    echo "An Xcode build host and the matching Qt iOS kit are required." >&2
    exit 1
fi

qt_bin_directory=$(cd -- "$(dirname -- "$qt_cmake")" && pwd)
qt_host_path=${QT_HOST_PATH:-"$qt_bin_directory/../../macos"}
if [[ ! -d "$qt_host_path/lib/cmake/Qt6HostInfo" ]]; then
    echo "Install matching Qt macOS host tools or set QT_HOST_PATH to their location." >&2
    exit 1
fi
qt_host_path=$(cd -- "$qt_host_path" && pwd)

mobile_directory=$(cd -- "$(dirname -- "$0")" && pwd)
source_directory=$(cd -- "$mobile_directory/../.." && pwd)
mkdir -p "$build_directory"
build_directory=$(cd -- "$build_directory" && pwd)/"$sdk"
mkdir -p "$build_directory"

export DEVELOPER_DIR=${DEVELOPER_DIR:-/Applications/Xcode.app/Contents/Developer}
sdk_path=$(xcrun --sdk "$sdk" --show-sdk-path)
compiler=$(xcrun --sdk "$sdk" --find clang)
deployment_target=17.0

case "$sdk" in
    iphoneos)
        clang_target="arm64-apple-ios$deployment_target"
        ;;
    iphonesimulator)
        clang_target="arm64-apple-ios$deployment_target-simulator"
        ;;
esac

transport_directory="$build_directory/preview-transport"
mkdir -p "$transport_directory"
archive="$transport_directory/dockpipe_mobile_transport.a"
cgo_flags="-target $clang_target -isysroot \"$sdk_path\""
(
    cd "$source_directory"
    GOWORK=off GOOS=ios GOARCH=arm64 CGO_ENABLED=1 \
        CC="\"$compiler\"" CGO_CFLAGS="$cgo_flags" CGO_LDFLAGS="$cgo_flags" \
        go build -trimpath -ldflags "-X main.previewPairingMode=enabled" -buildmode=c-archive -o "$archive" ./src/dockpipe-mobile/bridge
)

signing_options=(-DCMAKE_XCODE_ATTRIBUTE_CODE_SIGNING_ALLOWED=NO)
if [[ "$sdk" == iphoneos && -n "${DOCKPIPE_IOS_TEAM:-}" ]]; then
    signing_options=(
        -DCMAKE_XCODE_ATTRIBUTE_CODE_SIGNING_ALLOWED=YES
        -DCMAKE_XCODE_ATTRIBUTE_CODE_SIGN_STYLE=Automatic
        "-DCMAKE_XCODE_ATTRIBUTE_DEVELOPMENT_TEAM=$DOCKPIPE_IOS_TEAM"
    )
fi

"$qt_cmake" -S "$mobile_directory" -B "$build_directory/preview-app" -G Xcode \
    "-DCMAKE_OSX_SYSROOT=$sdk" -DCMAKE_OSX_ARCHITECTURES=arm64 \
    "-DCMAKE_OSX_DEPLOYMENT_TARGET=$deployment_target" \
    "-DQT_HOST_PATH=$qt_host_path" -DCMAKE_CONFIGURATION_TYPES=Debug -DDOCKPIPE_MOBILE_PREVIEW_BUILD=ON \
    "-DDOCKPIPE_APNS_ENTITLEMENTS=${DOCKPIPE_APNS_ENTITLEMENTS:-}" \
    "-DDOCKPIPE_BIOMETRIC_CHECK=${DOCKPIPE_BIOMETRIC_CHECK:-OFF}" \
    "-DDOCKPIPE_EXPERIMENTAL_IOS_WEB_BROWSER=${DOCKPIPE_EXPERIMENTAL_IOS_WEB_BROWSER:-OFF}" \
    "-DDOCKPIPE_MOBILE_PREVIEW_TRANSPORT_LIBRARY=$archive" "${signing_options[@]}"
cmake --build "$build_directory/preview-app" --config Debug --target dockpipe-mobile
