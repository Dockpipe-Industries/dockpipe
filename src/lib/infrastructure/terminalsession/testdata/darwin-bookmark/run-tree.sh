#!/bin/bash
set -euo pipefail
if [[ "$(uname -s)" != Darwin ]]; then
    printf 'This fixture requires macOS.\n' >&2
    exit 2
fi

source_dir=$(cd "$(dirname "$0")" && pwd)
scratch=$(mktemp -d /private/tmp/dockpipe-tree-test.XXXXXX)
trap 'rm -rf "$scratch"' EXIT

app="$scratch/TerminalTreeProof.app"
mkdir -p "$app/Contents/MacOS"
cat > "$app/Contents/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
    <key>CFBundleIdentifier</key><string>com.dockpipe.terminal.tree-proof</string>
    <key>CFBundleName</key><string>TerminalTreeProof</string>
    <key>CFBundleExecutable</key><string>terminal-tree-probe</string>
    <key>CFBundlePackageType</key><string>APPL</string>
    <key>CFBundleVersion</key><string>1</string>
</dict>
</plist>
PLIST
binary="$app/Contents/MacOS/terminal-tree-probe"
xcrun clang -Wall -Wextra -Werror "$source_dir/tree.c" -o "$binary"
codesign --force -s - --entitlements "$source_dir/entitlements.plist" "$app"
codesign --verify --strict "$app"
if xcrun clang -Wall -Wextra -Werror -fblocks "$source_dir/endpoint.c" -lEndpointSecurity -o "$scratch/endpoint"; then
    "$scratch/endpoint"
fi

/usr/bin/python3 "$source_dir/tree.py" "$binary"
