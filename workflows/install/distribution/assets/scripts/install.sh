#!/usr/bin/env sh
# Install dockpipe on Linux or macOS from checksum-verified GitHub Releases.
#
#   curl -fsSL https://raw.githubusercontent.com/Dockpipe-Industries/dockpipe/master/workflows/install/distribution/assets/scripts/install.sh | sh
#
# Optional env:
#   DOCKPIPE_VERSION=1.2.3   Pin tag (default: latest release)
#   DOCKPIPE_REPO=owner/repo  Fork releases
set -eu

REPO="${DOCKPIPE_REPO:-Dockpipe-Industries/dockpipe}"
VERSION="${DOCKPIPE_VERSION:-}"
if [ -n "${DOCKPIPE_DOWNLOAD_BASE:-}" ] && [ -z "$VERSION" ]; then
  echo "DOCKPIPE_DOWNLOAD_BASE requires DOCKPIPE_VERSION" >&2
  exit 1
fi
linux_process_started() {
  awk '{ sub(/^.*[)] /, ""); print $20 }' "/proc/$1/stat" 2>/dev/null
}

valid_boot_identity() {
  case "$1" in
    *[!0-9a-f-]*) return 1 ;;
    ????????-????-????-????-????????????) return 0 ;;
    *) return 1 ;;
  esac
}

prepare_linux_portable_download() {
  boot="$(cat /proc/sys/kernel/random/boot_id)"
  started="$(linux_process_started "$$")"
  if ! valid_boot_identity "$boot"; then
    echo "Could not identify the kernel for the portable installer" >&2
    exit 1
  fi
  case "$started" in
    "" | *[!0-9]*) echo "Could not identify the portable installer process" >&2; exit 1 ;;
  esac

  owner="$(id -u)"
  pid_namespace="$(stat -Lc %i /proc/self/ns/pid)"
  staging_root="${TMPDIR:-/tmp}/dockpipe-portable-install.$owner.$pid_namespace"
  if ! mkdir -m 700 -- "$staging_root" 2>/dev/null && [ ! -d "$staging_root" ]; then
    echo "Could not create the portable installer staging directory: $staging_root" >&2
    exit 1
  fi
  if [ -L "$staging_root" ] || [ "$(stat -c '%u:%a' -- "$staging_root")" != "$owner:700" ]; then
    echo "Portable installer staging must be private and owned by the current user: $staging_root" >&2
    exit 1
  fi

  # Each download directory names the kernel boot and process start identity
  # that own it. A reused PID cannot claim a previous installer's workspace.
  for directory in "$staging_root"/download.*; do
    [ -d "$directory" ] && [ ! -L "$directory" ] || continue
    IFS=. read -r prefix prior_boot prior_pid prior_start suffix remainder <<EOF
${directory##*/}
EOF
    [ "$prefix" = download ] && [ -z "$remainder" ] && valid_boot_identity "$prior_boot" || continue
    case "$prior_pid" in "" | 0 | *[!0-9]*) continue ;; esac
    case "$prior_start" in "" | *[!0-9]*) continue ;; esac
    case "$suffix" in *[!a-zA-Z0-9]*) continue ;; ??????) ;; *) continue ;; esac
    if [ "$prior_boot" = "$boot" ] && [ -d "/proc/$prior_pid" ]; then
      observed="$(linux_process_started "$prior_pid")" || continue
      [ -n "$observed" ] && [ "$observed" != "$prior_start" ] || continue
    fi
    rm -rf -- "$directory"
  done

  TMP="$(mktemp -d "$staging_root/download.$boot.$$.$started.XXXXXX")"
}

if [ "${DOCKPIPE_INSTALL_MODE:-}" = portable ] && [ "$(uname -s)" = Linux ] \
    && [ -r /proc/sys/kernel/random/boot_id ]; then
  prepare_linux_portable_download
else
  TMP="$(mktemp -d "${TMPDIR:-/tmp}/dockpipe-install.XXXXXX")"
fi
trap 'rm -rf -- "$TMP"' EXIT INT TERM

if command -v curl >/dev/null 2>&1; then
  fetch() { curl -fsSL "$1"; }
elif command -v wget >/dev/null 2>&1; then
  fetch() { wget -qO- "$1"; }
else
  echo "Need curl or wget" >&2
  exit 1
fi

if [ -z "$VERSION" ]; then
  VERSION="$(fetch "https://api.github.com/repos/${REPO}/releases/latest" | sed -n 's/.*"tag_name": *"v\{0,1\}\([^"]*\)".*/\1/p' | head -1)"
fi
case "$VERSION" in
  *[!0-9.]* | .* | *..*) echo "Invalid release version" >&2; exit 1 ;;
esac
VERSION="${VERSION#v}"
if [ -z "$VERSION" ]; then
  echo "Could not determine release version" >&2
  exit 1
fi

arch="$(uname -m)"
case "$arch" in
  x86_64) goarch=amd64 ;;
  aarch64 | arm64) goarch=arm64 ;;
  *) echo "Unsupported architecture: $arch (need x86_64 or aarch64)" >&2; exit 1 ;;
esac

base="${DOCKPIPE_DOWNLOAD_BASE:-https://github.com/${REPO}/releases/download/v${VERSION}}"
fetch "${base}/SHA256SUMS.txt" > "$TMP/SHA256SUMS.txt"
download() {
  file="$1"
  fetch "${base}/${file}" > "$TMP/$file"
  expected="$(awk -v name="$file" '$2 == name {print $1}' "$TMP/SHA256SUMS.txt")"
  [ "${#expected}" = 64 ] || { echo "Missing checksum: $file" >&2; exit 1; }
  if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "$TMP/$file" | cut -d ' ' -f1)"
  else
    actual="$(shasum -a 256 "$TMP/$file" | cut -d ' ' -f1)"
  fi
  [ "$actual" = "$expected" ] || { echo "Checksum mismatch: $file" >&2; exit 1; }
}
os="$(uname -s)"
case "$os" in
  Linux) goos=linux ;;
  Darwin) goos=darwin ;;
  *) echo "Use the Windows installer on Windows" >&2; exit 1 ;;
esac
id=
if [ "$goos" = linux ] && [ -f /etc/os-release ]; then
  id="$(
    # shellcheck source=/dev/null
    . /etc/os-release
    printf '%s' "${ID:-}"
  )"
fi
if [ "${DOCKPIPE_INSTALL_MODE:-}" = portable ] || [ "$goos" = darwin ]; then
  id=portable
fi

run_root() {
  manager=$1
  if [ "$(id -u)" != 0 ]; then
    if ! sudo --version >/dev/null 2>&1; then
      echo "Cannot run $manager as root. Check sudo or use DOCKPIPE_INSTALL_MODE=portable." >&2
      exit 1
    fi
    if ! sudo "$manager" --version >/dev/null; then
      echo "Cannot run sudo $manager --version on $id/$goarch. Check sudo permissions and PATH or use DOCKPIPE_INSTALL_MODE=portable." >&2
      exit 1
    fi
    set -- sudo "$@"
  elif ! "$manager" --version >/dev/null 2>&1; then
    echo "Cannot run $manager --version on $id/$goarch. Check PATH or use DOCKPIPE_INSTALL_MODE=portable." >&2
    exit 1
  fi
  if ! "$@"; then
    echo "$manager failed on $id/$goarch. Check permissions and package compatibility before retrying." >&2
    exit 1
  fi
}

case "$id" in
  alpine)
    pkg="dockpipe_${VERSION}_linux_${goarch}.apk"
    download "$pkg"
    run_root apk add --allow-untrusted "$TMP/$pkg"
    ;;
  fedora | rhel | centos | rocky | almalinux)
    pkg="dockpipe_${VERSION}_linux_${goarch}.rpm"
    download "$pkg"
    if command -v dnf >/dev/null 2>&1; then
      run_root dnf install -y "$TMP/$pkg"
    elif command -v yum >/dev/null 2>&1; then
      run_root yum install -y "$TMP/$pkg"
    else
      run_root rpm -Uvh "$TMP/$pkg"
    fi
    ;;
  arch | archlinux | endeavouros | manjaro)
    pkg="dockpipe_${VERSION}_linux_${goarch}.pkg.tar.zst"
    download "$pkg"
    run_root pacman -U --noconfirm "$TMP/$pkg"
    ;;
  debian | ubuntu | pop | linuxmint | zorin)
    pkg="dockpipe_${VERSION}_${goarch}.deb"
    download "$pkg"
    run_root apt-get install -y "$TMP/$pkg"
    ;;
  *)
    echo "Installing portable tarball for $goos/$goarch"
    tgz="dockpipe_${VERSION}_${goos}_${goarch}.tar.gz"
    download "$tgz"
    install_dir="${DOCKPIPE_INSTALL_DIR:-${HOME}/.local/bin}"
    mkdir -p "$install_dir"
    tar -xzf "$TMP/$tgz" -C "$TMP" dockpipe
    install -m 755 "$TMP/dockpipe" "$install_dir/dockpipe"
    shell="${SHELL:-/bin/sh}"
    case "$shell" in
      */bash) rc="${HOME}/.bashrc" ;;
      */zsh) rc="${HOME}/.zshrc" ;;
      *) rc="${HOME}/.profile" ;;
    esac
    echo "Add $install_dir to PATH in $rc if needed."
    ;;
esac

echo "Installed dockpipe ${VERSION}. Ensure Docker and bash are available: dockpipe doctor"
