#!/usr/bin/env bash

# Homebrew can build its full dependency chain from source on Intel runners.
# Use the upstream universal binary, without installing anything system-wide.
enable_native_ccache() {
  local version=4.14.4
  local digest=de1429cbcd37d761c5b01153aa99f6f7df7b9a6796d0bd6661bea72782954c72
  local package="ccache-$version-darwin"
  local url="https://github.com/ccache/ccache/releases/download/v$version/$package.tar.gz"
  local archive="$RUNNER_TEMP/$package.tar.gz"

  if ! curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
      --connect-timeout 10 --max-time 30 --max-filesize 16777216 --output "$archive" "$url"; then
    echo '::warning::ccache download unavailable, continuing with an uncached native build.'
    return 0
  fi

  printf '%s  %s\n' "$digest" "$archive" | shasum -a 256 -c -
  tar -xzf "$archive" -C "$RUNNER_TEMP" "$package/ccache"

  export CCACHE_DIR="$RUNNER_TEMP/ccache"
  export CCACHE_TEMPDIR="$RUNNER_TEMP/ccache-tmp"
  export CCACHE_MAXSIZE=512M
  export CCACHE_COMPILERCHECK=content
  native_ccache="$RUNNER_TEMP/$package/ccache"
  export CMAKE_CXX_COMPILER_LAUNCHER="$native_ccache"
  "$CMAKE_CXX_COMPILER_LAUNCHER" --zero-stats
}
