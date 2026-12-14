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


build="$RUNNER_TEMP/dockpipe-native-symbols"
# Match the release configuration and collect bounded layout timings.
# Profiling is compiled out of normal product builds.
cmake -S src/dockpipe-app -B "$build" \
  -DCMAKE_BUILD_TYPE=Release -DBUILD_TESTING=ON \
  -DCMAKE_CXX_FLAGS=-DDOCKPIPE_PROFILE_DASHBOARD_LAYOUT \
  "-DDOCKPIPE_RELEASE_VERSION=$(cat VERSION)" \
  "-DCMAKE_OSX_ARCHITECTURES=$(uname -m)" -DCMAKE_OSX_DEPLOYMENT_TARGET=13.0
build_started=$SECONDS
cmake --build "$build" --parallel "$build_jobs" --target terminal-widget-test dockpipe-terminal-host
printf 'Native desktop target build took %s seconds with %s workers.\n' "$((SECONDS - build_started))" "$build_jobs"
if [[ -n "${native_ccache:-}" ]]; then
  "$native_ccache" --show-stats
fi

test_tmp="$(mktemp -d "$RUNNER_TEMP/terminal-widget.XXXXXX")"
export TMPDIR="$(cd "$test_tmp" && pwd -P)"
export DOCKPIPE_BIN="$git_cli"
export DOCKPIPE_TERMINAL_PROVIDER="$build/dockpipe-terminal-host"
export QT_LOGGING_RULES=qt.webenginecontext.debug=true
export QT_QUICK_BACKEND=software
export QTWEBENGINE_CHROMIUM_FLAGS=--disable-gpu
unset GH_TOKEN GITHUB_TOKEN
cd "$build"

python3 -u - <<'PY'
from pathlib import Path
import os
import subprocess
import time

def observe(label, arguments):
    print("Terminal widget diagnostic", label, flush=True)
    started = time.monotonic()
    report = Path(os.environ["TMPDIR"]) / (label + ".sample")
    with subprocess.Popen(["./terminal-widget-test", "-v2", *arguments]) as process:
        try:
            for deadline in (12, 32, 45):
                try:
                    return process.wait(timeout=max(0, started + deadline - time.monotonic()))
                except subprocess.TimeoutExpired:
                    if deadline == 45:
                        print("Terminal widget reached its 45-second deadline", flush=True)
                        return 124

                try:
                    sample = subprocess.run(
                        ["/usr/bin/sample", str(process.pid), "1", "10", "-file", str(report)],
                        timeout=6, check=False,
                    )
                    if sample.returncode == 0:
                        with report.open(errors="replace") as stream:
                            for index, line in enumerate(stream):
                                if index >= 180 or line.startswith("Binary Images:"):
                                    break
                                if index > 10:
                                    print(line.rstrip()[:320])
                except (OSError, subprocess.TimeoutExpired) as error:
                    print("Sampling unavailable", error)
        finally:
            if process.poll() is None:
                process.kill()
                process.wait()
            print(label, "elapsed", round(time.monotonic() - started, 2))

result = observe("original", [])
if result:
    observe("first-renderer", ["firstRendererKeepsHostWindow"])
    observe("managed-renderer", ["managedOpensOnceAndReusesSessions"])
raise SystemExit(result)
PY
