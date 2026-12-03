#!/usr/bin/env bash
set -euo pipefail
if ! command -v rg >/dev/null; then
  sudo apt-get update
  sudo apt-get install -y --no-install-recommends ripgrep
fi

python3 workflows/ci/core/assets/scripts/test.py
bash tests/run_tests.sh
