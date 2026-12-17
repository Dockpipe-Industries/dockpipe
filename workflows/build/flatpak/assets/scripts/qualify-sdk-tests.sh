#!/usr/bin/env bash
# Qualify the full SDK suite against the app and the CLI staged by this build.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../../../.." && pwd)"
out="$(realpath "${1:?Flatpak build output directory}")"
app="$out/app"
source_dir="$root/src/dockpipe-app"
browser_sdk="$(realpath "${DOCKPIPE_FLATPAK_BROWSER_SDK:?Flatpak Browser SDK}")"
IFS= read -r cli_sha256 < "$out/cli-sha256.txt"

ctest_parallel=()
case "${DOCKPIPE_FLATPAK_TEST_JOBS:-}" in
  '') ;;
  1|2|3|4)
    ctest_parallel=(--parallel "$DOCKPIPE_FLATPAK_TEST_JOBS")
    ;;
  *)
    printf '%s\n' 'DOCKPIPE_FLATPAK_TEST_JOBS must be between 1 and 4.' >&2
    exit 1
    ;;
esac

# The SDK's BaseApp cannot spawn nested Flatpak instances. Only this test
# sandbox disables Chromium sandboxing. The installed package keeps it enabled.
state="$out/sdk-test"
mkdir -p "$state"/{home,config,data,state,cache}
test_report="$(mktemp "$state/ctest.XXXXXXXX.xml")"
flatpak build --filesystem="$source_dir:ro" --filesystem="$out:ro" --filesystem="$out/qt-build" --filesystem="$state" --filesystem="$browser_sdk:ro" --env=QT_QPA_PLATFORM=offscreen \
  --env="HOME=$state/home" --env="XDG_CONFIG_HOME=$state/config" \
  --env="XDG_DATA_HOME=$state/data" --env="XDG_STATE_HOME=$state/state" \
  --env="XDG_CACHE_HOME=$state/cache" --env=DOCKPIPE_BIN=/app/libexec/dockpipe/dockpipe \
  --env=DOCKPIPE_STUDIO_TEST_CLI=/app/libexec/dockpipe/dockpipe \
  --env=DOCKPIPE_GIT_TEST_CLI=/app/libexec/dockpipe/dockpipe \
  --env=DOCKPIPE_TEST_CORE_CLI=/app/libexec/dockpipe/dockpipe \
  --env="DOCKPIPE_TEST_CORE_CLI_SHA256=$cli_sha256" \
  --env=DOCKPIPE_TERMINAL_PROVIDER=/app/libexec/dockpipe/dockpipe-terminal-host \
  --env=QTWEBENGINEPROCESS_PATH=/app/bin/QtWebEngineProcess \
  --env=QT_QUICK_BACKEND=software --env=QTWEBENGINE_CHROMIUM_FLAGS=--disable-gpu \
  --env=DOCKPIPE_TEST_FLATPAK_HOST_NATIVE=0 \
  --env=QTWEBENGINE_DISABLE_SANDBOX=1 "$app" \
  ctest --test-dir "$out/qt-build" --output-on-failure --no-tests=error --timeout 120 \
    --label-exclude installed-platform --output-junit "$test_report" "${ctest_parallel[@]}"

python3 "$root/workflows/shared/ctest_result.py" --report "$test_report" \
  --require package-navigation-sidebar --require package-navigation-keyboard \
  --require package-navigation-compact --require package-navigation-view \
  --require workspace-split-view --require package-surface \
  --require native-display-session --require terminal-widget --require dashboard-package-widget
