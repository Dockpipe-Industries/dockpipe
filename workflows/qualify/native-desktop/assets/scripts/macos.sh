#!/usr/bin/env bash
set -euo pipefail
jobs="$1"

cd "$DOCKPIPE_SOURCE_ROOT"
scripts=workflows/qualify/native-desktop/assets/scripts
source "$scripts/macos-workers.sh"
build_jobs="$jobs"
if [[ -n "${DOCKPIPE_NATIVE_BUILD_JOBS:-}" ]]; then
  build_jobs="$(native_build_workers "$DOCKPIPE_NATIVE_BUILD_JOBS")"
fi

# Hosted VMs are disposable. Stable include and build paths allow cross-run cache hits.
if [[ -n "${DOCKPIPE_NATIVE_ROOT:-}" ]]; then
  mkdir -p "$DOCKPIPE_NATIVE_ROOT"
  export RUNNER_TEMP="$DOCKPIPE_NATIVE_ROOT"
  source "$scripts/macos-ccache.sh"
  enable_native_ccache
fi

GOMAXPROCS="$jobs" python3 workflows/qualify/native-desktop/assets/scripts/workspace-git.py "$jobs"
git_cli="$RUNNER_TEMP/dockpipe-git-runtime"
GOMAXPROCS="$jobs" go build -p "$jobs" -trimpath -ldflags='-s -w' -o "$git_cli" ./src/cmd
export DOCKPIPE_GIT_TEST_CLI="$git_cli"

source "$scripts/macos-qt.sh"

case "$(uname -m)" in
  arm64) browser_platform=darwin-arm64 ;;
  x86_64) browser_platform=darwin-amd64 ;;
  *) echo 'Unsupported macOS Browser SDK platform' >&2; exit 1 ;;
esac
"$DOCKPIPE_BIN" --workflow-file workflows/dependencies/browser-sdk/config.yml --workdir "$DOCKPIPE_SOURCE_ROOT" -- \
  --lock workflows/dependencies/browser-sdk/assets/spatialweb-browser.lock.json \
  --platform "$browser_platform" --output "$RUNNER_TEMP/browser-sdk"
export CMAKE_PREFIX_PATH="$RUNNER_TEMP/browser-sdk:$CMAKE_PREFIX_PATH"

python3 -m unittest discover -s workflows/build/desktop/tests -p test_native_symbol_boundaries.py -v
python3 workflows/qualify/native-desktop/assets/scripts/dmg-proof.py

build="$RUNNER_TEMP/dockpipe-native-symbols"
# Match the release configuration and collect bounded layout timings.
# Profiling is compiled out of normal product builds.
cmake -S src/dockpipe-app -B "$build" \
  -DCMAKE_BUILD_TYPE=Release -DBUILD_TESTING=ON \
  -DCMAKE_CXX_FLAGS=-DDOCKPIPE_PROFILE_DASHBOARD_LAYOUT \
  "-DDOCKPIPE_RELEASE_VERSION=$(cat VERSION)" \
  "-DCMAKE_OSX_ARCHITECTURES=$(uname -m)" -DCMAKE_OSX_DEPLOYMENT_TARGET=13.0
build_started=$SECONDS
cmake --build "$build" --parallel "$build_jobs" --target dockpipe-native-desktop-qualification
printf 'Native desktop target build took %s seconds with %s workers.\n' "$((SECONDS - build_started))" "$build_jobs"
if [[ -n "${native_ccache:-}" ]]; then
  "$native_ccache" --show-stats
fi

macdeployqt "$build/DockPipe.app" -always-overwrite
python3 workflows/package/macos/assets/scripts/protect-owned-binaries.py \
  "$build/DockPipe.app" "$RUNNER_TEMP/dockpipe-native-symbol-audit.json"

# Keep file fixtures on one path spelling when macOS exposes /var via a symlink.
test_tmp="$(mktemp -d "$RUNNER_TEMP/dockpipe-native-test.XXXXXX")"
test_tmp="$(cd "$test_tmp" && pwd -P)"
test_report="$test_tmp/ctest.junit.xml"
TMPDIR="$test_tmp" DOCKPIPE_BIN="$git_cli" DOCKPIPE_TERMINAL_PROVIDER="$build/dockpipe-terminal-host" \
QT_LOGGING_RULES=qt.webenginecontext.debug=true QT_QUICK_BACKEND=software QTWEBENGINE_CHROMIUM_FLAGS=--disable-gpu \
ctest --test-dir "$RUNNER_TEMP/dockpipe-native-symbols" --verbose --no-tests=error --timeout 120 --parallel "$jobs" --output-junit "$test_report" \
  -R '^(qualification-workflow-launch|dashboard-(package-widget|workspace|browser-performance|files|file-views)|terminal-(shell-catalog|session|widget)|workspace-package-manager|workspace-split-view|package-surface|package-navigation-(sidebar|keyboard|compact|view)|native-display-session|project-files(-graph|-markdown)?|web-mermaid-renderer|remote-launcher(-apps|-dashboard)?|launcher-settings|launcher-status-bar|browser|browser-canvas-mode|dashboard-canvas-widgets|canvas-widget-presentation|browser-extensions|browser-extension-(package|store|crx)|project-git|git-(commit-queue|repository-conflict|history-widget))$'

python3 workflows/shared/ctest_result.py --report "$test_report" \
  --require remote-launcher --require remote-launcher-apps --require remote-launcher-dashboard \
  --require package-navigation-sidebar --require package-navigation-keyboard \
  --require package-navigation-compact --require package-navigation-view \
  --require workspace-split-view --require package-surface --require native-display-session \
  --require terminal-widget --require dashboard-package-widget --require dashboard-browser-performance
