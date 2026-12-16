#!/usr/bin/env bash
# Native Qt desktop build. Output stays outside the authored source tree.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../../../.." && pwd)"
enable_qualification=OFF
if [[ "${1:-}" == --enable-qualification ]]; then
  enable_qualification=ON
  shift
fi
diagnostic_product_source=""
if [[ "${1:-}" == --diagnose-layout ]]; then
  [[ "$enable_qualification" == ON ]] || {
    echo 'Layout diagnosis requires package display qualification.' >&2
    exit 1
  }
  diagnostic_product_source="${2:?full unchanged product source}"
  shift 2
  diagnostic_output="${DOCKPIPE_LAYOUT_DIAGNOSTICS:?Private layout diagnostic output required}"
fi
version="${1:?version}"
out="${2:?output directory}"
build_jobs="${DOCKPIPE_NATIVE_BUILD_JOBS:-2}"
if [[ -n "$diagnostic_product_source" ]]; then
  build_jobs=2
fi
case "$build_jobs" in
  1|2|3|4) ;;
  *) echo 'DOCKPIPE_NATIVE_BUILD_JOBS must be between 1 and 4.' >&2; exit 1 ;;
esac

test_jobs="${DOCKPIPE_NATIVE_TEST_JOBS:-}"
case "$test_jobs" in
  ''|1|2) ;;
  *) echo 'DOCKPIPE_NATIVE_TEST_JOBS must be 1 or 2.' >&2; exit 1 ;;
esac

mkdir -p "$out"
out="$(cd "$out" && pwd)"
if [[ -n "$diagnostic_product_source" ]]; then
  diagnostic_output="$(python3 -c 'from pathlib import Path; import sys; print(Path(sys.argv[1]).resolve())' "$diagnostic_output")"
  [[ "$diagnostic_output/" != "$out/"* && "$out/" != "$diagnostic_output/"* ]] || {
    echo 'Layout diagnostics must be outside release artifacts.' >&2
    exit 1
  }
  python3 "$root/workflows/build/desktop/assets/scripts/layout-diagnostics.py" guard \
    --product-source "$diagnostic_product_source" --evidence "$diagnostic_output"
fi
if [[ -n "${DOCKPIPE_PRIVATE_DEBUG_DIR:-}" ]]; then
  private_debug="$(python3 - "$DOCKPIPE_PRIVATE_DEBUG_DIR" <<'PY'
from pathlib import Path
import sys

print(Path(sys.argv[1]).resolve())
PY
  )"
  [[ "$private_debug/" != "$out/"* ]] || {
    echo 'Private build diagnostics must be outside release artifacts.' >&2
    exit 1
  }
  mkdir -p "$private_debug"
  build="$(mktemp -d "$private_debug/native-build.XXXXXX")"
else
  build="$(mktemp -d)"
fi
cleanup_build() {
  local status=$?
  if [[ -n "$diagnostic_product_source" ]]; then
    for diagnostic_file in CMakeCache.txt Testing/Temporary/LastTest.log Testing/Temporary/LastTestsFailed.log; do
      if [[ -f "$build/$diagnostic_file" ]]; then
        cp "$build/$diagnostic_file" "$diagnostic_output/$(basename "$diagnostic_file")" || status=1
      fi
    done
  fi
  if [[ "$status" == 0 || -z "${DOCKPIPE_PRIVATE_DEBUG_DIR:-}" ]]; then
    rm -rf "$build"
  else
    echo "Build failed; private diagnostics retained at $build" >&2
  fi
  return "$status"
}
trap cleanup_build EXIT
browser_sdk="$(python3 -c 'from pathlib import Path; import sys; print(Path(sys.argv[1]).resolve(strict=True))' "${DOCKPIPE_BROWSER_SDK:?Prepare the exact public Browser SDK first}")"
case "$(uname -s):$(uname -m)" in
  Linux:x86_64) browser_platform=linux-amd64; qt_kit=gcc_64 ;;
  Linux:aarch64|Linux:arm64) browser_platform=linux-arm64; qt_kit=gcc_arm64 ;;
  Darwin:x86_64) browser_platform=darwin-amd64 ;;
  Darwin:arm64) browser_platform=darwin-arm64 ;;
  *) echo 'Unsupported native Browser SDK platform' >&2; exit 1 ;;
esac
export DOCKPIPE_BROWSER_SDK="$browser_sdk"
python3 "$root/workflows/dependencies/browser-sdk/assets/scripts/browser-runtime.py" --sdk "$browser_sdk" --platform "$browser_platform"
args=(-S "$root/src/dockpipe-app" -B "$build" -DCMAKE_BUILD_TYPE=Release
      "-DDOCKPIPE_RELEASE_VERSION=$version"
      "-DDOCKPIPE_ENABLE_QUALIFICATION=$enable_qualification")
prefixes="$browser_sdk${CMAKE_PREFIX_PATH:+;$CMAKE_PREFIX_PATH}"
if [[ "$(uname -s)" == Darwin ]]; then
  if [[ -n "${DOCKPIPE_NATIVE_RELEASE_API:-}" ]]; then
    args+=("-DDOCKPIPE_NATIVE_RELEASE_API=$DOCKPIPE_NATIVE_RELEASE_API"
           "-DDOCKPIPE_NATIVE_RELEASE_SOURCE=${DOCKPIPE_NATIVE_RELEASE_SOURCE:?missing source revision}"
           "-DDOCKPIPE_NATIVE_RELEASE_PLATFORM=$browser_platform")
  fi
  args+=("-DCMAKE_OSX_ARCHITECTURES=$(uname -m)" -DCMAKE_OSX_DEPLOYMENT_TARGET=13.0)
else
  export DOCKPIPE_QT_ROOT="${DOCKPIPE_QT_ROOT:-/opt/Qt/6.10.3/$qt_kit}"
  [[ "$("$DOCKPIPE_QT_ROOT/bin/qmake" -query QT_VERSION)" == 6.10.3 ]]
  # Executable RUNPATH does not resolve the installed Browser SDK's indirect Qt dependencies.
  # Scope lookup to the verified build SDKs; packaged runtime smoke clears these paths.
  export LD_LIBRARY_PATH="$DOCKPIPE_QT_ROOT/lib:$browser_sdk/lib"
  prefixes="$browser_sdk;$DOCKPIPE_QT_ROOT${CMAKE_PREFIX_PATH:+;$CMAKE_PREFIX_PATH}"
  args+=(
         -DDOCKPIPE_REQUIRE_REMOTE_BROWSER=ON
         "-DCMAKE_CXX_FLAGS_RELEASE=-O2 -g -DNDEBUG -ffile-prefix-map=$root=. -ffile-prefix-map=$build=.")
fi
if [[ "${DOCKPIPE_BUILD_COCKPIT:-0}" != 0 ]]; then
  echo 'Cockpit source builds belong to dockpipe-packages; consume its qualified package store.' >&2
  exit 1
fi
args+=("-DCMAKE_PREFIX_PATH=$prefixes")
if [[ -n "$diagnostic_product_source" ]]; then
  args+=(-DCMAKE_CXX_FLAGS=-DDOCKPIPE_PROFILE_DASHBOARD_LAYOUT)
fi
if [[ "${DOCKPIPE_QUALIFY_COCKPIT:-0}" == 1 ]]; then
  [[ "$(uname -s)" == Linux && "$(uname -m)" == x86_64 ]]
  export DOCKPIPE_GIT_TEST_CLI="$root/src/bin/dockpipe"
  [[ -x "$DOCKPIPE_GIT_TEST_CLI" ]]
  python3 "$root/workflows/qualify/cockpit/assets/scripts/prepare-cockpit.py" verify-store \
    --lock "$root/workflows/qualify/cockpit/assets/cockpit.lock.json" --store "${DOCKPIPE_COCKPIT_STORE:?Verified Cockpit store required}"
  assets="$(python3 "$root/workflows/qualify/cockpit/assets/scripts/prepare-cockpit.py" extract \
    --lock "$root/workflows/qualify/cockpit/assets/cockpit.lock.json" --store "$DOCKPIPE_COCKPIT_STORE" --output "$build/cockpit-runtime")"
  args+=("-DDOCKPIPE_COCKPIT_ASSETS=$assets")
fi
cmake "${args[@]}"
if [[ "${DOCKPIPE_QUALIFY_COCKPIT:-0}" == 1 ]]; then
  python3 "$root/workflows/qualify/cockpit/assets/scripts/prepare-cockpit.py" verify-compiler \
    --lock "$root/workflows/qualify/cockpit/assets/cockpit.lock.json" --store "$DOCKPIPE_COCKPIT_STORE" --build "$build"
fi
build_started=$SECONDS
cmake --build "$build" --parallel "$build_jobs"
printf 'Native desktop build took %s seconds with %s compile workers.\n' "$((SECONDS - build_started))" "$build_jobs"

# Keep the CLI and its provider together without shadowing the CLI fixtures
# used by test executables in the build directory.
test_bin="$build/release-test-bin"
mkdir -p "$test_bin"
install -m 755 "$root/src/bin/dockpipe" "$test_bin/dockpipe"
install -m 755 "$build/dockpipe-terminal-host" "$test_bin/dockpipe-terminal-host"
(
  # The workflow runner exposes its bootstrap CLI. CTest needs the candidate.
  unset DOCKPIPE_BIN
  export PATH="$test_bin:$PATH"
  TMPDIR="$(cd "${TMPDIR:-/tmp}" && pwd -P)"
  export TMPDIR
  if [[ -n "$diagnostic_product_source" ]]; then
    python3 "$root/workflows/build/desktop/assets/scripts/layout-diagnostics.py" ctest \
      --build "$build" --evidence "$diagnostic_output"
    exit 0
  fi

  export DOCKPIPE_GIT_TEST_CLI="$test_bin/dockpipe"
  test_report="$build/desktop-regression.xml"
  ctest_options=(--output-junit "$test_report")
  if [[ -n "$test_jobs" ]]; then
    ctest_options+=(--parallel "$test_jobs")
  fi
  if [[ "$(uname -s)" == Linux ]]; then
    # The terminal test checks actual X11 compositing. Tests that require an
    # offscreen platform keep their own CTest environment settings.
    # The inner Bash expands the CTest arguments.
    # shellcheck disable=SC2016
    LC_ALL=C.UTF-8 QT_QPA_PLATFORM=xcb xvfb-run -a bash -ec '
      xcompmgr &
      compositor=$!
      cleanup_compositor() {
        kill "$compositor" 2>/dev/null || true
        wait "$compositor" 2>/dev/null || true
      }
      trap cleanup_compositor EXIT
      ctest --test-dir "$1" --output-on-failure "${@:2}"
    ' bash "$build" "${ctest_options[@]}"
  else
    ctest --test-dir "$build" --output-on-failure "${ctest_options[@]}"
  fi

  python3 "$root/workflows/shared/ctest_result.py" --report "$test_report" \
    --require project-git --require project-git-responsive
)
if [[ "${DOCKPIPE_QUALIFY_COCKPIT:-0}" == 1 ]]; then
  [[ ! -e "$out/cockpit-store" ]]
  cp -R "$DOCKPIPE_COCKPIT_STORE" "$out/cockpit-store"
fi
if [[ "$(uname -s)" == Darwin ]]; then
  bash "$root/workflows/package/macos/assets/scripts/package.sh" "$version" "$build/DockPipe.app" "$out"
else
  bash "$root/workflows/build/desktop/assets/scripts/build-deb.sh" "$version" "$build/dockpipe-launcher" "$out"
fi
