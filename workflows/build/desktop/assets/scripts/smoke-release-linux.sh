#!/usr/bin/env bash
set -euo pipefail
bash workflows/build/desktop/assets/scripts/smoke-linux.sh "${DOCKPIPE_ADAPTER_0}" "${DOCKPIPE_RELEASE_ROOT:-release}/artifacts"
