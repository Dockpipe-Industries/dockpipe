#!/usr/bin/env bash
# Exercise real container isolation, workflow outputs, and a corrupt artifact.
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
CLI="${REPO_ROOT}/src/bin/dockpipe"
source "$(dirname "${BASH_SOURCE[0]}")/helpers.sh"

if [[ "${OS:-}" == "Windows_NT" ]]; then
  echo "test_chain_outputs SKIP: Linux Docker workflow fixture"
  exit 0
fi

tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
project="$tmp/project"
mkdir -p "$tmp/caller" "$project/workflows"
cp -R "$REPO_ROOT/tests/integration-tests/fixtures/workflow-output-chain" "$project/workflows/"
cd "$tmp/caller"

run_chain() {
  "$CLI" --workflow workflow-output-chain --workdir "$project" --runtime docker --no-compile-deps --no-vault "$@"
}

run_chain --env DOCKPIPE_CHAIN_CORRUPT=0 | tee "$tmp/success.log"
grep -q "workflow output chain verified" "$tmp/success.log"

if run_chain --env DOCKPIPE_CHAIN_CORRUPT=1 > "$tmp/corrupt.log" 2>&1; then
  echo "corrupted workflow artifact unexpectedly passed" >&2
  exit 1
fi
if ! grep -q "workflow artifact checksum mismatch" "$tmp/corrupt.log" ||
   grep -q "workflow output chain verified" "$tmp/corrupt.log"; then
  cat "$tmp/corrupt.log" >&2
  exit 1
fi

echo "test_chain_outputs OK"
