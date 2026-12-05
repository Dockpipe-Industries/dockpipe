#!/usr/bin/env bash
set -euo pipefail
set -euo pipefail
GNUPGHOME="$(mktemp -d)"
export GNUPGHOME
trap 'rm -rf "$GNUPGHOME"' EXIT
chmod 700 "$GNUPGHOME"
gpg --batch --passphrase '' --quick-generate-key 'Dockpipe dry-run (not for publication)' rsa3072 sign 1d
APT_SIGNING_FINGERPRINT="$(gpg --with-colons --list-secret-keys | awk -F: '$1 == "fpr" {print $10; exit}')"
export APT_SIGNING_FINGERPRINT
release_root="${DOCKPIPE_RELEASE_ROOT:-release}"
bash workflows/publish/apt/assets/scripts/build-apt.sh "$release_root/artifacts" "$release_root/apt"
