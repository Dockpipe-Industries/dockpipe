#!/usr/bin/env bash
# Run integration tests. Require Docker. Run from repo root: bash tests/integration-tests/run.sh
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$REPO_ROOT"
DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

tests=("$DIR"/test_*.sh)
if (($#)); then
  tests=()
  for name in "$@"; do
    if [[ ! "$name" =~ ^test_[A-Za-z0-9_-]+\.sh$ || ! -f "$DIR/$name" || -L "$DIR/$name" ]]; then
      echo "Invalid integration test selection: $name" >&2
      exit 2
    fi
    tests+=("$DIR/$name")
  done
fi

failed=0
failed_tests=()
log_dir="${TMPDIR:-/tmp}/dockpipe-integration-logs-${RANDOM}-${RANDOM}"
mkdir -p "$log_dir"

# Isolate inherited workflow context before invoking the current product CLI.
source "$DIR/helpers.sh"

# act on Windows runs these Linux tests inside a runner container while Docker
# commands still target the host daemon. Keep temp files under the checkout so
# nested containers can see them, and use root in nested containers so Windows-
# backed mounts stay writable.
if [[ "${ACT:-}" == "true" ]]; then
  export TMPDIR="${REPO_ROOT}/bin/.dockpipe/tmp/act-host"
  export TMP="$TMPDIR"
  export TEMP="$TMPDIR"
  export DOCKPIPE_FORCE_ROOT_CONTAINER=1
  mkdir -p "$TMPDIR"
  chmod 0777 "$TMPDIR" 2>/dev/null || true
fi

if ! command -v docker &>/dev/null; then
  echo "Error: docker not in PATH. Integration tests require Docker." >&2
  exit 1
fi
# Hosted Docker checks run on Linux. On macOS, Homebrew installs GNU timeout
# as gtimeout. Keep the direct local route usable when coreutils is absent.
preflight_limit=()
case_limit=()
if command -v timeout &>/dev/null; then
  timeout_command=timeout
elif command -v gtimeout &>/dev/null; then
  timeout_command=gtimeout
else
  timeout_command=
  echo "GNU timeout is unavailable. Docker checks will use the caller's deadline." >&2
fi
if [[ -n "$timeout_command" ]]; then
  preflight_limit=("$timeout_command" --kill-after=10s 3m)
  case_limit=("$timeout_command" --kill-after=10s 5m)
fi

if ! "${preflight_limit[@]}" docker run --rm debian:bookworm-slim true; then
  echo "Error: docker run failed. Ensure Docker is running and you can run containers." >&2
  exit 1
fi

timings=('### Docker integration tests' '' '| Case | Seconds | Result |' '| --- | ---: | --- |')
for f in "${tests[@]}"; do
  [[ -f "$f" ]] || continue
  name="$(basename "$f")"
  log_file="$log_dir/${name}.log"
  echo "--- $name ---"
  started=$SECONDS
  outcome=passed
  if "${case_limit[@]}" bash "$f" 2>&1 | tee "$log_file"; then
    :
  else
    statuses=("${PIPESTATUS[@]}")
    status=${statuses[0]}
    if ((status == 0)); then
      status=${statuses[1]}
    fi
    failed=1
    failed_tests+=("$name")
    if [[ ${#case_limit[@]} -gt 0 && ( $status -eq 124 || $status -eq 137 ) ]]; then
      outcome="timed out or killed ($status)"
    else
      outcome="failed ($status)"
    fi
  fi
  elapsed=$((SECONDS - started))
  echo "$name: $outcome in ${elapsed}s"
  timings+=("| \`$name\` | $elapsed | $outcome |")
done

if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
  if ! printf '%s\n' "${timings[@]}" '' >> "$GITHUB_STEP_SUMMARY"; then
    echo "Docker integration timing summary is unavailable." >&2
  fi
fi

if [[ $failed -ne 0 ]]; then
  echo "Failed integration tests: ${failed_tests[*]}"
  for name in "${failed_tests[@]}"; do
    log_file="$log_dir/${name}.log"
    echo "--- ${name} failure log tail ---"
    if [[ -f "$log_file" ]]; then
      tail -120 "$log_file"
    else
      echo "missing log file: $log_file"
    fi
  done
fi

if [[ $failed -eq 0 ]]; then
  echo "All integration tests passed."
else
  echo "Some integration tests failed."
  exit 1
fi
