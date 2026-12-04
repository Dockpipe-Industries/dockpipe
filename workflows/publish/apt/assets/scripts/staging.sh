#!/usr/bin/env bash
set -euo pipefail
set -euo pipefail
GNUPGHOME="$(mktemp -d)"
export GNUPGHOME
trap 'rm -rf "$GNUPGHOME"' EXIT
chmod 700 "$GNUPGHOME"
printf '%s' "$APT_SIGNING_KEY" | gpg --batch --import
release_root="${DOCKPIPE_RELEASE_ROOT:-release}"
bash workflows/publish/apt/assets/scripts/build-apt.sh "$release_root/artifacts" "$release_root/apt"
