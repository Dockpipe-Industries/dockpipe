#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../../../.." && pwd)"
version="${1:?version}"
app="${2:?built DockPipe.app}"
out="${3:?output directory}"
mode="${4:-}"
case "$(uname -m)" in
  arm64) arch=arm64 ;;
  x86_64) arch=amd64 ;;
  *) echo 'Unsupported macOS architecture' >&2; exit 1 ;;
esac
work="$(mktemp -d)"
work="$(cd "$work" && pwd -P)"
cleanup() {
  status=$?
  if (( status == 0 )); then
    rm -rf "$work"
  else
    echo "macOS packaging evidence retained at $work" >&2
  fi
}
trap cleanup EXIT
scripts="$root/workflows/package/macos/assets/scripts"
if [[ "$mode" == --signed-app ]]; then
  : "${DOCKPIPE_MAC_NOTARY_KEY:?Missing notary key}"
  arch="${RELEASE_ARCH:?Missing signed architecture}"
  codesign --verify --deep --strict "$app"
else
  bash "$scripts/prepare-app-bundle.sh" "$app"
fi
identity="${DOCKPIPE_MAC_APP_IDENTITY:--}"

accept_app() {
  [[ "$identity" != - && -n "${DOCKPIPE_MAC_INSTALLER_IDENTITY:-}" ]] || { echo 'Notarization requires both Developer ID identities' >&2; exit 1; }
  ditto -c -k --keepParent "$app" "$work/notarize.zip"
  python3 -I "$scripts/notarize.py" "$work/notarize.zip" app "$app"
  spctl --assess --type execute "$app"
}

archive_app() {
  # Homebrew owns the app and uses its formula for the terminal command.
  ditto -c -k --keepParent "$app" "$out/dockpipe-desktop_${version}_darwin_${arch}.zip"
}

build_pkg() {
  # The direct DMG installs both through Apple's Installer, including the CLI link.
  mkdir -p "$work/payload/Applications" "$work/payload/usr/local/bin" "$work/scripts" "$work/dmg"
  ditto "$app" "$work/payload/Applications/DockPipe.app"
  ln -s /Applications/DockPipe.app/Contents/MacOS/dockpipe-cli "$work/payload/usr/local/bin/dockpipe"
  install -m 755 "$root/workflows/package/macos/assets/scripts/preinstall" "$work/scripts/preinstall"
  pkgbuild --analyze --root "$work/payload" "$work/components.plist"
  # Keep updates at /Applications; do not relocate a managed app to an old user copy.
  python3 "$root/workflows/package/macos/assets/scripts/configure-components.py" "$work/components.plist"
  pkg_args=(--root "$work/payload" --component-plist "$work/components.plist" --scripts "$work/scripts"
            --identifier com.dockpipe.desktop --version "$version" --install-location /)
  if [[ -n "${DOCKPIPE_MAC_INSTALLER_IDENTITY:-}" ]]; then
    pkg_args+=(--sign "$DOCKPIPE_MAC_INSTALLER_IDENTITY" --timestamp)
  fi
  pkgbuild "${pkg_args[@]}" "$work/dmg/Install Dockpipe.pkg"
}

accept_pkg() {
  pkgutil --check-signature "$work/dmg/Install Dockpipe.pkg" > "$work/installer-signature.txt"
  if [[ "$mode" == --signed-app ]]; then
    grep -F "$DOCKPIPE_MAC_INSTALLER_IDENTITY" "$work/installer-signature.txt"
  fi
  python3 -I "$scripts/notarize.py" "$work/dmg/Install Dockpipe.pkg" pkg "$work/dmg/Install Dockpipe.pkg"
  spctl --assess --type install "$work/dmg/Install Dockpipe.pkg"
}

build_dmg() {
  printf '%s\n' 'Open Install Dockpipe.pkg to install Dockpipe in Applications and the dockpipe terminal command.' \
    'Use one installation method: this installer or Homebrew.' > "$work/dmg/Read Me.txt"
  dmg="$out/dockpipe-desktop_${version}_darwin_${arch}.dmg"
  bash "$root/workflows/package/macos/assets/scripts/create-dmg.sh" "$work/dmg" "$dmg"
}

accept_dmg() {
  codesign --sign "$identity" --timestamp "$dmg"
  python3 -I "$scripts/notarize.py" "$dmg" dmg "$dmg"
  codesign --verify --strict "$dmg"
  spctl --assess --type open --context context:primary-signature "$dmg"
}

if [[ -n "${DOCKPIPE_MAC_NOTARY_PROFILE:-}${DOCKPIPE_MAC_NOTARY_KEY:-}" ]]; then
  "${DOCKPIPE_MAC_SIGNING_POLICY:?Build the PipeLang signing policy first}" "$work/plan" desktop >/dev/null
  while IFS= read -r operation || [[ -n "$operation" ]]; do
    case "$operation" in
      accept_app|archive_app|build_pkg|accept_pkg|build_dmg|accept_dmg) "$operation" </dev/null ;;
      *) echo "Unknown packaging operation" >&2; exit 1 ;;
    esac
  done < "$work/plan"
else
  archive_app
  build_pkg
  build_dmg
fi
