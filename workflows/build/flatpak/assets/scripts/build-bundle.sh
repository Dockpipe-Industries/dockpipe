#!/usr/bin/env bash
set -euo pipefail

output="${1:?Flatpak output directory}"
version="${2:?numeric release version}"
arch="${3:?Flatpak architecture}"

if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  printf '%s\n' 'Expected numeric release version.' >&2
  exit 1
fi
if [[ "$arch" != amd64 && "$arch" != arm64 ]]; then
  printf '%s\n' 'Expected amd64 or arm64 Flatpak architecture.' >&2
  exit 1
fi

flatpak build-bundle --runtime-repo=https://flathub.org/repo/flathub.flatpakrepo \
  "$output/repo" "$output/dockpipe-desktop_${version}_linux_${arch}.flatpak" com.dockpipe.Dockpipe staging
