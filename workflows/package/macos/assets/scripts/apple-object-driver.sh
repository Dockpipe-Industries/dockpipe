#!/usr/bin/env bash
set -euo pipefail

[[ "$#" == 4 && "$1" == -O2 && "$2" == -filetype=obj && "$3" == -o && "$4" == - ]]
exec /usr/bin/clang -target arm64-apple-macosx11.0.0 -c -O2 -x ir - -o -
