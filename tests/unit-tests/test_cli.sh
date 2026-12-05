#!/usr/bin/env bash
# Tests for CLI argument parsing and template resolution.
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
CLI="${DOCKPIPE_TEST_DOCKPIPE_BIN:-${REPO_ROOT}/src/bin/dockpipe}"

test_help() {
  local out
  out="$("$CLI" --help)"
  grep -q "dockpipe" <<<"$out"
  out="$("$CLI" -h)"
  grep -q "dockpipe" <<<"$out"
  echo "test_help OK"
}

test_no_dash() {
  local out
  out=$("$CLI" --image alpine 2>&1) || true
  if echo "$out" | grep -q "expected -- before command"; then
    echo "test_no_dash OK"
  else
    echo "test_no_dash FAIL: expected error when -- is missing (got: $out)"
    return 1
  fi
}

test_no_command() {
  local out
  out=$("$CLI" -- 2>&1) || true
  if echo "$out" | grep -q "no command"; then
    echo "test_no_command OK"
  else
    echo "test_no_command FAIL: expected error when no command after -- (got: $out)"
    return 1
  fi
}

assert_docker_image() {
  local image="$1"
  local build_image="$2"
  shift 2

  : > "$DOCKPIPE_TEST_BUILD_IMAGE"
  : > "$DOCKPIPE_TEST_RUN_IMAGE"
  local out
  if ! out=$("$CLI" --workdir "$fixture/project" --no-data "$@" -- true 2>&1); then
    printf 'CLI rejected %s: %s\n' "$*" "$out" >&2
    return 1
  fi

  local actual_build actual_run
  actual_build=$(cat "$DOCKPIPE_TEST_BUILD_IMAGE")
  actual_run=$(cat "$DOCKPIPE_TEST_RUN_IMAGE")
  if [[ "$actual_build" != "$build_image" || "$actual_run" != "$image" ]]; then
    printf 'Incorrect image for %s: built %q and ran %q, wanted %q and %q\n' \
      "$*" "$actual_build" "$actual_run" "$build_image" "$image" >&2
    return 1
  fi
}

test_action_path_resolution() {
  local out
  if out=$("$CLI" --workdir "$fixture/project" --action "$fixture/missing-action" -- true 2>&1); then
    echo "test_action_path_resolution FAIL: missing action unexpectedly succeeded" >&2
    return 1
  fi
  if [[ "$out" != *"action script not found: $fixture/missing-action"* ]]; then
    printf 'test_action_path_resolution FAIL: %s\n' "$out" >&2
    return 1
  fi
  echo "test_action_path_resolution OK"
}

test_container_arguments() (
  local fixture
  fixture="$(mktemp -d)"
  trap 'rm -rf -- "$fixture"' EXIT
  mkdir -p "$fixture/bin" "$fixture/project" "$fixture/system" "$fixture/global"
  export XDG_STATE_HOME="$fixture/state" XDG_CACHE_HOME="$fixture/cache"
  export DOCKPIPE_SYSTEM_ROOT="$fixture/system" DOCKPIPE_GLOBAL_ROOT="$fixture/global"
  export DOCKPIPE_TEST_BUILD_IMAGE="$fixture/build-image" DOCKPIPE_TEST_RUN_IMAGE="$fixture/run-image"

  # Record the real CLI's image build and command run at the Docker boundary.
  cat > "$fixture/bin/docker" <<'DOCKER'
#!/usr/bin/env bash
set -euo pipefail
case "$1" in
  version|--version|rm) ;;
  build)
    while [[ $# -gt 1 && "$1" != -t ]]; do
      shift
    done
    [[ "$1" == -t && $# -ge 2 ]]
    printf '%s\n' "$2" >> "$DOCKPIPE_TEST_BUILD_IMAGE"
    ;;
  run)
    [[ "${@: -1}" == true ]]
    printf '%s\n' "${@: -2:1}" >> "$DOCKPIPE_TEST_RUN_IMAGE"
    ;;
  *)
    printf 'Unexpected Docker command: %s\n' "$*" >&2
    exit 1
    ;;
esac
DOCKER
  chmod +x "$fixture/bin/docker"
  export PATH="$fixture/bin:$PATH"

  assert_docker_image dockpipe-base-dev dockpipe-base-dev --template base-dev
  assert_docker_image dockpipe-dev dockpipe-dev --template dev
  # An uncatalogued name is forwarded to Docker as an image.
  assert_docker_image agent-dev "" --template agent-dev
  assert_docker_image claude "" --template claude
  assert_docker_image no-such-template "" --template no-such-template
  echo "test_template_resolution OK"

  assert_docker_image alpine "" --image alpine
  echo "test_image_option OK"
  test_action_path_resolution
)

run_tests() {
  test_help
  test_no_dash
  test_no_command
  test_container_arguments
}

run_tests
