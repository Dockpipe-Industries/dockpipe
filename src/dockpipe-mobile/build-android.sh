#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 3 ]]; then
    echo "Usage: bash build-android.sh {arm64-v8a|x86_64} /path/to/qt-cmake /path/to/build" >&2
    exit 2
fi

abi=$1
qt_cmake=$2
build_directory=$3
case "$abi" in
    arm64-v8a)
        go_arch=arm64
        ndk_arch=aarch64
        ;;
    x86_64)
        go_arch=amd64
        ndk_arch=x86_64
        ;;
    *)
        echo "Unsupported Android ABI. Choose arm64-v8a or x86_64." >&2
        exit 2
        ;;
esac

sdk=${ANDROID_SDK_ROOT:-${ANDROID_HOME:-}}
ndk=${ANDROID_NDK_ROOT:-"$sdk/ndk/27.2.12479018"}
if [[ -z "$sdk" || ! -d "$sdk/platforms/android-36" || ! -d "$ndk/toolchains/llvm/prebuilt" || ! -x "$qt_cmake" ]]; then
    echo "Set ANDROID_SDK_ROOT and install Android SDK 36, the supported NDK, and the matching Qt Android kit." >&2
    exit 1
fi
sdk=$(cd -- "$sdk" >/dev/null && pwd)
ndk=$(cd -- "$ndk" >/dev/null && pwd)

qt_bin_directory=$(cd -- "$(dirname -- "$qt_cmake")" && pwd)
case "$(uname -s)" in
    Linux) host_kit=gcc_64 ;;
    Darwin) host_kit=macos ;;
    *) echo "Use a Linux or macOS build host." >&2; exit 1 ;;
esac
qt_host_path=${QT_HOST_PATH:-"$qt_bin_directory/../../$host_kit"}
if [[ ! -d "$qt_host_path/lib/cmake/Qt6HostInfo" ]]; then
    echo "Install the matching Qt host tools or set QT_HOST_PATH to their location." >&2
    exit 1
fi
qt_host_path=$(cd -- "$qt_host_path" && pwd)

minimum_api=28
compilers=("$ndk"/toolchains/llvm/prebuilt/*/bin/"$ndk_arch-linux-android$minimum_api-clang")
if [[ ${#compilers[@]} != 1 || ! -x "${compilers[0]}" ]]; then
    echo "Could not find the NDK compiler for $abi." >&2
    exit 1
fi

mobile_directory=$(cd -- "$(dirname -- "$0")" && pwd)
source_directory=$(cd -- "$mobile_directory/../.." && pwd)
mkdir -p "$build_directory"
build_directory=$(cd -- "$build_directory" && pwd)/"$abi"
mkdir -p "$build_directory"

transport_directory="$build_directory/preview-transport"
mkdir -p "$transport_directory"
transport="$transport_directory/libdockpipe_mobile_transport.so"
(
    cd "$source_directory"
    GOWORK=off GOOS=android GOARCH="$go_arch" CGO_ENABLED=1 CC="\"${compilers[0]}\"" \
        go build -trimpath -ldflags "-X main.previewPairingMode=enabled" -buildmode=c-shared -o "$transport" ./src/dockpipe-mobile/bridge
)
cp "$transport_directory/libdockpipe_mobile_transport.h" "$transport_directory/dockpipe_mobile_transport.h"

"$qt_cmake" -S "$mobile_directory" -B "$build_directory/preview-app" \
    -DCMAKE_BUILD_TYPE=Debug -DCMAKE_CONFIGURATION_TYPES=Debug -DDOCKPIPE_MOBILE_PREVIEW_BUILD=ON \
    "-DDOCKPIPE_FIREBASE_RESOURCES=${DOCKPIPE_FIREBASE_RESOURCES:-}" \
    "-DDOCKPIPE_BIOMETRIC_CHECK=${DOCKPIPE_BIOMETRIC_CHECK:-OFF}" \
    "-DANDROID_ABI=$abi" "-DANDROID_PLATFORM=android-$minimum_api" \
    "-DANDROID_SDK_ROOT=$sdk" "-DANDROID_NDK_ROOT=$ndk" "-DQT_HOST_PATH=$qt_host_path" \
    -DQT_ANDROID_BUILD_ALL_ABIS=OFF "-DDOCKPIPE_MOBILE_PREVIEW_TRANSPORT_LIBRARY=$transport"
cmake --build "$build_directory/preview-app" --config Debug --target apk
