#!/usr/bin/env bash

native_build_workers() {
  case "$1" in
    auto)
      local cores memory workers memory_limit
      cores="$(sysctl -n hw.physicalcpu)" || return 1
      memory="$(sysctl -n hw.memsize)" || return 1

      # Reserve 2 GiB for macOS and budget 3 GiB per concurrent Qt compilation.
      memory_limit=$(( (memory / 1073741824 - 2) / 3 ))
      workers="$cores"
      if (( workers > memory_limit )); then
        workers="$memory_limit"
      fi

      if (( workers > 4 )); then
        workers=4
      elif (( workers < 1 )); then
        workers=1
      fi

      printf 'Native build capacity: %s cores, %s bytes, %s workers.\n' "$cores" "$memory" "$workers" >&2
      printf '%s\n' "$workers"
      ;;
    1|2|3|4)
      printf '%s\n' "$1"
      ;;
    *)
      echo 'DOCKPIPE_NATIVE_BUILD_JOBS must be auto or between 1 and 4.' >&2
      return 1
      ;;
  esac
}
