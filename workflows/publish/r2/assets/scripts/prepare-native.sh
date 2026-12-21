#!/usr/bin/env bash
# Run before signing or publishing. Only pinned public assets are required.
set -euo pipefail
umask 077
version=0.2.1
case "${DOCKPIPE_RELEASE_CHANNEL:?release channel required}" in
  staging) tag_suffix=-staging ;;
  stable|production) tag_suffix= ;;
  *) exit 2 ;;
esac

test "$(uname -sm)" = "Linux x86_64"
root=$(pwd -P)
: "${GITHUB_ENV:?}"
case "$root${RUNNER_TEMP:-}${DOCKPIPE_INSTALL_CACHE:-}" in
  *$'\n'*|*$'\r'*) exit 2 ;;
esac
pins="$root/release/r2bulk-candidates/$version/linux-x64.inputs.json"
lock="$root/release/r2bulk.lock.json"
work=$(mktemp -d "${RUNNER_TEMP:?}/r2bulk.XXXXXXXX")
installer="$work/r2bulk-installer"

# Read one validated digest from the pinned platform inputs.
pin() {
  jq -er --arg key "$1" 'select(.schema == 1 and .target == "linux-x64" and .version == "0.2.1")
    | .[$key] | select(test("^[0-9a-f]{64}$"))' "$pins"
}
lock_sha=$(pin lock_sha256)
sdk=$(pin sdk_sha256)
installer_sha=$(pin installer_sha256)
test "$(sha256sum < "$lock" | cut -d' ' -f1)" = "$lock_sha"
cli_pin="$root/workflows/publish/r2/runner.lock.json"
if [[ -n ${R2_BULK_INPUTS_DIR:-} ]]; then
  cp "${DOCKPIPE_BOOTSTRAP_ARCHIVE:?offline CLI archive required}" "$work/cli.tar.gz"
  cp "$R2_BULK_INPUTS_DIR/r2bulk-installer" "$installer"
  cache=${DOCKPIPE_INSTALL_CACHE:?offline cache required}
  mode=offline
else
  base="https://github.com/Dockpipe-Industries/dockpipe-packages/releases/download/dockpipe.cloudflare.r2bulk-v$version-linux-x64$tag_suffix"
  url="$base/r2bulk-installer"
  curl -qfsSL --proto '=https' --proto-redir '=https' --max-redirs 3 --max-time 120 \
    --max-filesize 16777216 "$url" -o "$installer"
  cli_url=$(jq -er '.url | select(startswith("https://github.com/Dockpipe-Industries/dockpipe/releases/download/"))' "$cli_pin")
  curl -qfsSL --proto '=https' --proto-redir '=https' --max-redirs 3 --max-time 120 \
    --max-filesize 16777216 "$cli_url" -o "$work/cli.tar.gz"
  cache="$work/cache"
  mode=online
fi
test "$(sha256sum < "$installer" | cut -d' ' -f1)" = "$installer_sha"
# Keep the signature beside the installer for the independent offline workflow check.
for asset in SHA256SUMS SHA256SUMS.sig; do
  if [[ -n ${R2_BULK_INPUTS_DIR:-} ]]; then
    file="$R2_BULK_INPUTS_DIR/$asset"
    test -f "$file"
    test ! -L "$file"
    head -c 16385 "$file" > "$work/$asset"
  else
    curl -qfsSL --proto '=https' --proto-redir '=https' --max-redirs 3 --max-time 120 \
      --max-filesize 16384 "$base/$asset" -o "$work/$asset"
  fi
done
bash "$root/release/r2bulk-candidates/0.2.1/verify.sh" "$installer" "$lock"
if [[ $mode == online && $tag_suffix == -staging ]]; then
  bash "$root/release/r2bulk-candidates/0.2.1/stage-cache.sh" "$cache"
  mode=offline
fi
test "$(stat -c %s "$work/cli.tar.gz")" = "$(jq -er .size_bytes "$cli_pin")"
test "$(sha256sum < "$work/cli.tar.gz" | cut -d' ' -f1)" = "$(jq -er .sha256 "$cli_pin")"
test "$(tar -tzf "$work/cli.tar.gz")" = dockpipe
tar -xOzf "$work/cli.tar.gz" dockpipe > "$work/dockpipe"
test "$(stat -c %s "$work/dockpipe")" = "$(jq -er .executable_size_bytes "$cli_pin")"
chmod 700 "$installer" "$work/dockpipe"
test "$("$work/dockpipe" --version)" = "$(jq -er .version "$cli_pin")"
"$work/dockpipe" workflow validate "$root/workflows/publish/r2/pipelang.yml"
export PIPELANG_APPLICATION_STEPS=33554432
"$installer" "$root" "$cache" "$mode" runtime "$sdk" "$work/verified.env" "$lock" "$lock_sha"

# The publication workflow re-verifies the installed files offline.
{
  printf 'DOCKPIPE_BIN=%s\n' "$work/dockpipe"
  printf 'DOCKPIPE_INSTALLER_BIN=%s\nDOCKPIPE_INSTALLER_SHA256=%s\n' "$installer" "$installer_sha"
  printf 'DOCKPIPE_INSTALL_LOCK=%s\nDOCKPIPE_INSTALL_LOCK_SHA256=%s\n' "$lock" "$lock_sha"
  printf 'DOCKPIPE_INSTALL_MODE=offline\nDOCKPIPE_INSTALL_CACHE=%s\n' "$cache"
  printf 'PIPELANG_SDK_MANIFEST_SHA256=%s\n' "$sdk"
} >> "${GITHUB_ENV:?}"
