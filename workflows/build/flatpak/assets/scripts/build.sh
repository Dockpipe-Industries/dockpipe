#!/usr/bin/env bash
# Build the desktop against its actual Flatpak SDK, then test with the Platform.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../../../.." && pwd)"
version="${1:?numeric release version}"
cli="$(realpath "${2:?static native CLI}")"
store="${3:--}" # Explicit optional catalog store, or - for the standalone host.
out="${4:?fresh output directory}"
prepare_host=${5:-}
case "$prepare_host" in
  ''|--prepare-host-qualification) ;;
  *)
    printf '%s\n' 'Unknown Flatpak build mode.' >&2
    exit 1
    ;;
esac

qt_build_jobs="${DOCKPIPE_FLATPAK_BUILD_JOBS:-2}"
case "$qt_build_jobs" in
  1|2|3|4) ;;
  *) echo 'DOCKPIPE_FLATPAK_BUILD_JOBS must be between 1 and 4' >&2; exit 1 ;;
esac
case "${DOCKPIPE_FLATPAK_TEST_JOBS:-}" in
  ''|1|2|3|4) ;;
  *)
    printf '%s\n' 'DOCKPIPE_FLATPAK_TEST_JOBS must be between 1 and 4.' >&2
    exit 1
    ;;
esac

case "${DOCKPIPE_FLATPAK_DEFER_BUNDLE:-0}" in
  0|1) ;;
  *)
    printf '%s\n' 'DOCKPIPE_FLATPAK_DEFER_BUNDLE must be 0 or 1.' >&2
    exit 1
    ;;
esac

[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo 'Expected numeric release version' >&2; exit 1; }
[[ ! -e "$out" ]] || { echo 'Flatpak output directory must be new' >&2; exit 1; }
[[ "$("$cli" --version)" == "$version" ]] || { echo 'CLI version does not match release' >&2; exit 1; }
cli_sha256="$(sha256sum "$cli")"
cli_sha256="${cli_sha256%% *}"
app_id=com.dockpipe.Dockpipe
runtime_branch=6.10
arch="$(flatpak --default-arch)"
case "$arch" in
  x86_64) goarch=amd64 ;;
  aarch64) goarch=arm64 ;;
  *) echo "Unsupported Flatpak architecture: $arch" >&2; exit 1 ;;
esac
browser_sdk="$(realpath "${DOCKPIPE_FLATPAK_BROWSER_SDK:?Prepare the exact qualified Flatpak Browser SDK first}")"
private_browser_selection=
case "${DOCKPIPE_FLATPAK_ALLOW_PRIVATE_BROWSER:-0}" in
  0)
    [[ -z "${DOCKPIPE_FLATPAK_PRIVATE_BROWSER_SELECTION:-}" ]] || {
      echo 'A private Browser SDK selection requires explicit local opt-in' >&2
      exit 1
    }
    ;;
  1)
    private_browser_selection="$(realpath "${DOCKPIPE_FLATPAK_PRIVATE_BROWSER_SELECTION:?Select the owning private Browser SDK proof}")"
    ;;
  *) echo 'DOCKPIPE_FLATPAK_ALLOW_PRIVATE_BROWSER must be 0 or 1' >&2; exit 1 ;;
esac
# Real optional-package fixtures are selected only by their integration lane.
# Generic package ABI/loader fixtures remain in the ordinary CTest suite.
cockpit_mounts=()
cockpit_options=()
if [[ -n "${DOCKPIPE_FLATPAK_COCKPIT_ASSETS:-}" ]]; then
  cockpit_assets="$(realpath "$DOCKPIPE_FLATPAK_COCKPIT_ASSETS")"
  if [[ ! -d "$cockpit_assets" ]]; then
    echo 'Selected Cockpit compatibility assets directory is missing' >&2
    exit 1
  fi
  cockpit_mounts+=("--filesystem=$cockpit_assets:ro")
  cockpit_options+=("-DDOCKPIPE_COCKPIT_ASSETS=$cockpit_assets")
fi
browser_platform="linux-$goarch-flatpak-kde-6.10"
browser_lock="$root/workflows/build/flatpak/assets/spatialweb-flatpak-browser.lock.json"
python3 -B "$root/workflows/build/flatpak/assets/scripts/prepare-flatpak-browser-sdk.py" --lock "$browser_lock" \
  --platform "$browser_platform" --verify-installed-refs
if [[ -n "$private_browser_selection" ]]; then
  python3 -B "$root/workflows/build/flatpak/assets/scripts/prepare-private-browser-sdk.py" \
    --sdk "$browser_sdk" --selection "$private_browser_selection"
else
  python3 -B "$root/workflows/dependencies/browser-sdk/assets/scripts/browser-runtime.py" --sdk "$browser_sdk" \
    --lock "$browser_lock" --profile flatpak --platform "$browser_platform"
fi
# No implicit dependency installation or system changes in a release build.
flatpak info "org.kde.Sdk//$runtime_branch" >/dev/null
flatpak info "org.kde.Platform//$runtime_branch" >/dev/null
flatpak info "io.qt.qtwebengine.BaseApp//$runtime_branch" >/dev/null
mkdir -p "$out"
out="$(realpath "$out")"
printf '%s\n' "$cli_sha256" > "$out/cli-sha256.txt"
app="$out/app"
flatpak build-init --base=io.qt.qtwebengine.BaseApp --base-version="$runtime_branch" \
  "$app" "$app_id" org.kde.Sdk org.kde.Platform "$runtime_branch"
flatpak build --filesystem="$browser_sdk:ro" --filesystem="$root/workflows/build/flatpak/assets:ro" "$app" \
  bash "$root/workflows/build/flatpak/assets/scripts/verify-browser-abi.sh" "$browser_sdk" > "$out/browser-abi.txt"
mkdir -p "$app/files/bin" "$app/files/libexec/dockpipe"
if [[ -n "$private_browser_selection" ]]; then
  python3 -B "$root/workflows/build/flatpak/assets/scripts/prepare-private-browser-sdk.py" \
    --sdk "$browser_sdk" --selection "$private_browser_selection" \
    --runtime "$app/files/lib" --licenses "$app/files/share/licenses/SpatialWebBrowser"
  cp "$browser_sdk/private-consumer-receipt.json" "$out/private-browser-sdk.json"
else
  python3 "$root/workflows/dependencies/browser-sdk/assets/scripts/browser-runtime.py" --sdk "$browser_sdk" --lock "$browser_lock" --profile flatpak --platform "$browser_platform" \
    --runtime "$app/files/lib" --licenses "$app/files/share/licenses/SpatialWebBrowser"
fi
install -m755 "$cli" "$app/files/libexec/dockpipe/dockpipe"
for command in dockpipe dockpipe-launcher; do
  install -m755 "$root/workflows/build/flatpak/assets/scripts/entrypoint.sh" "$app/files/bin/$command"
done
python3 "$root/workflows/build/flatpak/assets/scripts/prepare-container-tools.py" "$goarch" "$app/files" \
  --cache "${DOCKPIPE_FLATPAK_DOWNLOAD_CACHE:-$out/downloads}"
install -m755 "$root/workflows/build/flatpak/assets/scripts/docker.sh" "$app/files/bin/docker"
install -m644 "$root/workflows/build/flatpak/assets/scripts/container-environment.sh" "$app/files/libexec/dockpipe/container-environment.sh"
install -m755 "$root/workflows/build/flatpak/assets/scripts/host-command.sh" "$app/files/bin/dockpipe-host-command"
for command in op code cursor codex claude npm systemctl loginctl pkexec nvidia-smi nvidia-ctk qemu-img qemu-system-x86_64; do
  printf '#!/usr/bin/env bash\nexec /app/bin/dockpipe-host-command %s "$@"\n' "$command" > "$app/files/bin/$command"
  chmod 755 "$app/files/bin/$command"
done
flatpak build --filesystem="$root/workflows/build/flatpak/assets:ro" "$app" \
  bash "$root/workflows/build/flatpak/assets/scripts/stage-sdk-tools.sh"
if [[ "$store" != - ]]; then
  python3 "$root/workflows/release/metadata/assets/scripts/release-artifacts.py" stage-store "$store" \
    --destination "$app/files/share/dockpipe"
fi

source_dir="$root/src/dockpipe-app"
# The SDK omits libXres. Bundle it so clients without _NET_WM_PID can be
# identified by the same X11 ownership protocol as native desktop builds.
xres_archive="$out/libXres-1.2.3.tar.xz"
# Split the four attempts between independent hosts. A bad digest is fatal.
xres_download=(curl --fail --location --proto '=https' --retry 1 --connect-timeout 15 --max-time 120 --output "$xres_archive")
if ! "${xres_download[@]}" https://xorg.freedesktop.org/archive/individual/lib/libXres-1.2.3.tar.xz; then
  "${xres_download[@]}" https://sources.buildroot.net/xlib_libXres/libXres-1.2.3.tar.xz
fi
printf '%s  %s\n' d2de8f5401d6c86a8992791654547eb8def585dfdc0c08cc16e24ef6aeeb69dc "$xres_archive" | sha256sum --check
tar -xJf "$xres_archive" -C "$out"
flatpak build --filesystem="$out" "$app" \
  meson setup "$out/xres-build" "$out/libXres-1.2.3" --prefix=/app --libdir=lib -Ddefault_library=shared
flatpak build --filesystem="$out" "$app" meson compile -C "$out/xres-build" -j 2
flatpak build --filesystem="$out" "$app" meson install -C "$out/xres-build"
mkdir -p "$app/files/share/licenses/libXRes"
install -m644 "$out/libXres-1.2.3/COPYING" "$app/files/share/licenses/libXRes/COPYING"
cmake_mounts=(
  "--filesystem=$source_dir:ro"
  "--filesystem=$browser_sdk:ro"
  "--filesystem=${browser_lock%/*}:ro"
  "${cockpit_mounts[@]}"
  "--filesystem=$out"
)
# Only the CMake build sees this writable cache. Keep it outside the exported app.
# GCC precompiled headers prevent strict ccache reuse of the launcher objects.
compiler_options=()
if [[ "${DOCKPIPE_FLATPAK_CCACHE:-0}" == 1 ]]; then
  compiler_cache="${RUNNER_TEMP:?}/ccache"
  mkdir -p "$compiler_cache"
  compiler_options+=(-DCMAKE_DISABLE_PRECOMPILE_HEADERS=ON)
  cmake_mounts+=(
    "--filesystem=$compiler_cache"
    "--env=CCACHE_DIR=$compiler_cache"
    --env=CCACHE_MAXSIZE=512M
    --env=CCACHE_COMPILERCHECK=content
    --env=CMAKE_CXX_COMPILER_LAUNCHER=/usr/bin/ccache
  )
  flatpak build "${cmake_mounts[@]}" "$app" /usr/bin/ccache --zero-stats
fi

flatpak build "${cmake_mounts[@]}" "$app" \
  cmake -S "$source_dir" -B "$out/qt-build" -DCMAKE_BUILD_TYPE=Release \
  "-DCMAKE_PREFIX_PATH=$browser_sdk;/app" \
  -DDOCKPIPE_BROWSER_ABI_PROFILE=flatpak-kde-6.10 \
  "${cockpit_options[@]}" "${compiler_options[@]}" \
  "-DDOCKPIPE_RELEASE_VERSION=$version"
qt_build_started=$SECONDS
# Qt embeds resource and generated translation mtimes. Use a fixed nonzero
# epoch so identical resources do not depend on checkout or build time.
flatpak build "${cmake_mounts[@]}" \
  --env=SOURCE_DATE_EPOCH=1 "$app" \
  cmake --build "$out/qt-build" --parallel "$qt_build_jobs"
printf 'Flatpak desktop compilation took %s seconds with %s workers.\n' "$((SECONDS - qt_build_started))" "$qt_build_jobs"
if [[ "${DOCKPIPE_FLATPAK_CCACHE:-0}" == 1 ]]; then
  flatpak build "${cmake_mounts[@]}" "$app" /usr/bin/ccache --show-stats --verbose
fi

# Tests exercise the core's public terminal/files protocols. Stage their actual
# adjacent providers first, then select the raw CLI explicitly in the SDK. The
# exported shell entrypoint is tested separately in the smaller Platform.
install -m755 "$out/qt-build/dockpipe-launcher" "$app/files/libexec/dockpipe/dockpipe-launcher"
cp -a "$out/qt-build"/libdockpipe-launcher-ui.so* "$app/files/libexec/dockpipe/"
install -m755 "$out/qt-build/dockpipe-workspace-reader" "$app/files/libexec/dockpipe/dockpipe-workspace-reader"
install -m755 "$out/qt-build/dockpipe-terminal-host" "$app/files/libexec/dockpipe/dockpipe-terminal-host"
if [[ -z "$prepare_host" ]]; then
  bash "$root/workflows/build/flatpak/assets/scripts/qualify-sdk-tests.sh" "$out"
fi

flatpak build --env=FLATPAK_DEST=/app --env="FLATPAK_ARCH=$arch" "$app" \
  bash /app/cleanup-BaseApp.sh
# Release compilation can still inherit private symbol/debug sections from
# linked objects. Enforce the public payload contract after deployment.
# The attested Browser SDK is dependency-owned and must remain byte-identical.
# Its immutable inventory is checked again after installation.
# Variables in this script belong to the Flatpak build environment.
# shellcheck disable=SC2016
flatpak build "$app" bash -c '
  set -euo pipefail
  for binary in /app/libexec/dockpipe/dockpipe-launcher /app/libexec/dockpipe/dockpipe-terminal-host /app/libexec/dockpipe/dockpipe-workspace-reader /app/libexec/dockpipe/libdockpipe-launcher-ui.so* /app/lib/libXRes.so*; do
    strip --strip-unneeded "$binary"
    if readelf --wide --sections "$binary" | grep -E "\\.(z?debug[_.]|symtab[[:space:]]|gnu_debugdata[[:space:]]|gdb_index[[:space:]])" >/dev/null; then
      echo "Private symbol sections remain in public Flatpak binary: $binary" >&2
      exit 1
    fi
  done

  expected_loader_path="\$ORIGIN:/app/lib:/app/lib/$1-linux-gnu"
  for binary in /app/libexec/dockpipe/dockpipe-launcher /app/libexec/dockpipe/libdockpipe-launcher-ui.so; do
    loader_path=$(readelf --wide --dynamic "$binary" | sed -nE "s/^.*\((RPATH|RUNPATH)\).*\[(.*)\]$/\2/p")
    if [[ "$loader_path" != "$expected_loader_path" ]]; then
      printf "Unexpected Flatpak loader path in %s: %s\n" "$binary" "$loader_path" >&2
      exit 1
    fi
  done
' _ "$arch"
install -m644 "$out/qt-build/dockpipe-syntax.rcc" "$app/files/libexec/dockpipe/dockpipe-syntax.rcc"
cp -R "$out/qt-build/syntax-licenses" "$app/files/libexec/dockpipe/"
mkdir -p "$app/files/share/applications" "$app/files/share/icons/hicolor/256x256/apps" \
  "$app/files/share/licenses/$app_id"
sed 's/^Icon=.*/Icon=com.dockpipe.Dockpipe/' \
  "$root/workflows/build/desktop/assets/dockpipe-launcher.desktop" \
  > "$app/files/share/applications/$app_id.desktop"
install -m644 "$source_dir/resources/icons/hicolor/256x256/apps/dockpipe-launcher.png" \
  "$app/files/share/icons/hicolor/256x256/apps/$app_id.png"
install -m644 "$root/LICENSE" "$app/files/share/licenses/$app_id/LICENSE"
flatpak build-finish --command=dockpipe-launcher --share=network --share=ipc \
  --socket=wayland --socket=fallback-x11 --device=dri --filesystem=home \
  --filesystem=/run/docker.sock --filesystem=xdg-run/docker.sock --filesystem=xdg-run/podman/podman.sock \
  --talk-name=org.freedesktop.Flatpak \
  --talk-name=org.kde.StatusNotifierWatcher \
  --env=DOCKPIPE_SYSTEM_ROOT=/app/share/dockpipe --env=DOCKPIPE_BIN=/app/bin/dockpipe "$app"

# Exercise runtime libraries, not the larger development SDK. No app installation.
python3 "$root/workflows/build/flatpak/assets/scripts/smoke.py" "$app"
flatpak info --show-commit "org.kde.Sdk//$runtime_branch" > "$out/sdk-commit.txt"
flatpak info --show-commit "org.kde.Platform//$runtime_branch" > "$out/runtime-commit.txt"
flatpak build-export "$out/repo" "$app" staging
if [[ -z "$prepare_host" && "${DOCKPIPE_FLATPAK_DEFER_BUNDLE:-0}" == 0 ]]; then
  bash "$root/workflows/build/flatpak/assets/scripts/build-bundle.sh" "$out" "$version" "$goarch"
fi
printf 'Built %s for linux-%s-flatpak-org.kde.Platform-%s\n' "$app_id" "$goarch" "$runtime_branch"
