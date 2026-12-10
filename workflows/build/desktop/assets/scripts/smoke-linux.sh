#!/usr/bin/env bash
# Real dependency resolution and startup in clean runtime-only environments.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../../../.." && pwd)"
version="${1:?version}"
out="$(realpath "${2:-$root/release/artifacts}")"
smoke_jobs="${DOCKPIPE_LINUX_SMOKE_JOBS:-1}"
case "$smoke_jobs" in
  1|2|3|4) ;;
  *) echo 'DOCKPIPE_LINUX_SMOKE_JOBS must be between 1 and 4.' >&2; exit 1 ;;
esac

scratch="$(mktemp -d)"
trap 'rm -rf "$scratch"' EXIT
probe="$scratch/browser"
mkdir "$probe"
case "$(uname -m)" in
  x86_64) distributions=(ubuntu:22.04 ubuntu:24.04 debian:12 debian:13); builder_version=22.04; qt_kit=gcc_64 ;;
  aarch64|arm64) distributions=(ubuntu:24.04); builder_version=24.04; qt_kit=gcc_arm64 ;;
  *) echo 'Unsupported Linux desktop smoke architecture' >&2; exit 1 ;;
esac
if [[ "$(uname -s)" == Linux ]]; then
  # This private qualification executable is never placed in the release directory.
  docker run --rm --user "$(id -u):$(id -g)" \
    --mount "type=bind,source=$root/workflows/build/desktop/assets,target=/checks,readonly" \
    --mount "type=bind,source=$probe,target=/probe" \
    "dockpipe-desktop-builder:ubuntu${builder_version}-qt6.10.3" bash -c '
      set -euo pipefail
      cd /probe
      printf "%s\n" "QT += webenginewidgets" "CONFIG += c++17 release" \
        "SOURCES = /checks/linux-browser-smoke.cpp" "TARGET = browser-smoke" \
        "QMAKE_RPATHDIR = /usr/lib/dockpipe/lib" > browser-smoke.pro
      "/opt/Qt/6.10.3/$1/bin/qmake" browser-smoke.pro
      make -j2
      mkdir network
      cd network
      printf "%s\n" "QT += widgets network" "CONFIG += c++17 release" \
        "SOURCES = /checks/linux-browser-network-smoke.cpp" "TARGET = browser-network-smoke" \
        "QMAKE_RPATHDIR = /usr/lib/dockpipe/lib" > browser-network-smoke.pro
      "/opt/Qt/6.10.3/$1/bin/qmake" browser-network-smoke.pro
      make -j2
    ' bash "$qt_kit"
fi

run_distribution() {
  local distribution="$1"
  docker run --rm --env DEBIAN_FRONTEND=noninteractive \
    --mount "type=bind,source=$out,target=/artifacts,readonly" \
    --mount "type=bind,source=$root/workflows/build/desktop/assets,target=/checks,readonly" \
    --mount "type=bind,source=$root/workflows/ci/runtime/assets/scripts/native-smoke.py,target=/native-smoke.py,readonly" \
    --mount "type=bind,source=$probe,target=/probe,readonly" \
    "$distribution" bash -c '
      set -euo pipefail
      version="$1"
      arch="$(dpkg --print-architecture)"
      # Minimal container images discard documentation by default. Real package
      # installations retain these notices; this test must inspect them too.
      sed -i "\\|^path-exclude=/usr/share/doc/|d" /etc/dpkg/dpkg.cfg.d/*
      apt-get update
      apt-get install -y --no-install-recommends python3 binutils xauth xvfb \
        "/artifacts/dockpipe_${version}_${arch}.deb" \
        "/artifacts/dockpipe-desktop_${version}_${arch}.deb"
      test -f /usr/share/applications/dockpipe-launcher.desktop
      test -f /usr/share/icons/hicolor/256x256/apps/dockpipe-launcher.png
      if [[ "$arch" == amd64 || "$arch" == arm64 ]]; then
        python3 /checks/scripts/check-linux-runtime.py /usr/lib/dockpipe
        ! dpkg-query -W -f="\${Depends}" dockpipe-desktop | grep -E "libqt6|qt6-qpa"
        test -f /usr/share/doc/dockpipe-desktop/qt/Qt-LGPL-3.txt
        test -f /usr/share/doc/dockpipe-desktop/qt/qtwebengine-6.10.3.spdx.json
        QT_QPA_PLATFORM=offscreen QT_PLUGIN_PATH=/usr/lib/dockpipe/plugins \
          QTWEBENGINEPROCESS_PATH=/usr/lib/dockpipe/libexec/QtWebEngineProcess \
          QTWEBENGINE_RESOURCES_PATH=/usr/lib/dockpipe/resources \
          QTWEBENGINE_LOCALES_PATH=/usr/lib/dockpipe/translations/qtwebengine_locales \
          QTWEBENGINE_CHROMIUM_FLAGS="--disable-gpu --disable-dev-shm-usage" \
          QTWEBENGINE_DISABLE_SANDBOX=1 /probe/browser-smoke
        QT_QPA_PLATFORM=xcb QT_PLUGIN_PATH=/usr/lib/dockpipe/plugins \
          QTWEBENGINE_CHROMIUM_FLAGS="--disable-gpu" QTWEBENGINE_DISABLE_SANDBOX=1 \
          xvfb-run -a /probe/network/browser-network-smoke /usr/bin/dockpipe-launcher
      fi
      python3 /checks/scripts/smoke.py /usr/bin/dockpipe-launcher /usr/bin/dockpipe
      python3 /native-smoke.py /usr/bin/dockpipe
      apt-get remove -y dockpipe-desktop
      test ! -e /usr/bin/dockpipe-launcher
      /usr/bin/dockpipe --version
    ' bash "$version"
}

if (( smoke_jobs == 1 || ${#distributions[@]} == 1 )); then
  for distribution in "${distributions[@]}"; do
    run_distribution "$distribution"
  done
  exit 0
fi

wait_for_batch() {
  local failed=0 index distribution
  for index in "${!pids[@]}"; do
    distribution="${batch[$index]}"
    if wait "${pids[$index]}"; then
      printf '\n=== %s desktop smoke passed ===\n' "$distribution"
    else
      printf '\n=== %s desktop smoke failed ===\n' "$distribution" >&2
      failed=1
    fi
    cat "$scratch/$distribution.log"
  done
  return "$failed"
}

# The container inputs are read-only. Wait for every started container before
# releasing the shared browser probe or reporting a failed batch.
pids=()
batch=()
for distribution in "${distributions[@]}"; do
  run_distribution "$distribution" > "$scratch/$distribution.log" 2>&1 &
  pids+=("$!")
  batch+=("$distribution")
  if (( ${#pids[@]} == smoke_jobs )); then
    wait_for_batch
    pids=()
    batch=()
  fi
done
wait_for_batch
