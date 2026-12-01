#!/bin/bash
set -euo pipefail
umask 077

if [[ "$(uname -s)" != Darwin ]]; then
    printf 'This fixture requires macOS.\n' >&2
    exit 2
fi

source_dir="$(cd -- "$(dirname -- "$0")" && pwd)"
fixture=$(mktemp -d /private/tmp/dockpipe-macos-bookmark.XXXXXX)
roots=$(mktemp -d "$HOME/Library/Application Support/Dockpipe Sandbox Proof.XXXXXX")
cleanup() {
    if [ -n "${listener:-}" ]; then
        kill "$listener" 2>/dev/null || true
        wait "$listener" 2>/dev/null || true
    fi
    rm -rf -- "$fixture" "$roots"
}
trap cleanup EXIT
/usr/bin/python3 - "$fixture/port" <<'PYTHON' &
import socket
import sys
from pathlib import Path

with socket.socket() as server:
    server.bind(("127.0.0.1", 0))
    server.listen()
    Path(sys.argv[1]).write_text(str(server.getsockname()[1]))
    while True:
        conn, _ = server.accept()
        conn.close()
PYTHON
listener=$!
for attempt in 1 2 3 4 5; do
    test ! -s "$fixture/port" || break
    sleep 1
done
port=$(cat "$fixture/port")
/usr/bin/nc -z -G 1 127.0.0.1 "$port"

mkdir "$roots/one" "$roots/two"
printf 'one\n' >"$roots/one/probe.txt"
printf 'two\n' >"$roots/two/probe.txt"
xcrun swiftc -module-cache-path "$fixture/module-cache" "$source_dir/probe.swift" -o "$fixture/bookmarker"
app="$fixture/TerminalProbe.app"
mkdir -p "$app/Contents/MacOS"
cat >"$app/Contents/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
    <key>CFBundleIdentifier</key><string>com.dockpipe.terminal.bookmark-proof</string>
    <key>CFBundleName</key><string>TerminalProbe</string>
    <key>CFBundleExecutable</key><string>terminal-probe</string>
    <key>CFBundlePackageType</key><string>APPL</string>
    <key>CFBundleVersion</key><string>1</string>
</dict>
</plist>
PLIST
binary="$app/Contents/MacOS/terminal-probe"
cp "$fixture/bookmarker" "$binary"
codesign --force -s - --identifier com.dockpipe.terminal.bookmark-proof --entitlements "$source_dir/entitlements.plist" "$app"
codesign --verify --strict "$app"
for folder in one two; do
    "$fixture/bookmarker" identity "$roots/$folder" > "$fixture/$folder.identity"
    "$fixture/bookmarker" bookmark "$roots/$folder" > "$fixture/$folder.transfer"
done
one_identity=$(cat "$fixture/one.identity")
two_identity=$(cat "$fixture/two.identity")
"$binary" mint "$roots/one" "$one_identity" ro < "$fixture/one.transfer" > "$fixture/one.bookmark"
"$binary" mint "$roots/two" "$two_identity" rw < "$fixture/two.transfer" > "$fixture/two.bookmark"
"$binary" check "$roots/one/probe.txt" "$roots/two/probe.txt" ONE "$port" "$one_identity" ro < "$fixture/one.bookmark" > "$fixture/one.log" 2>&1 &
one=$!
"$binary" check "$roots/two/probe.txt" "$roots/one/probe.txt" TWO "$port" "$two_identity" rw < "$fixture/two.bookmark" > "$fixture/two.log" 2>&1 &
two=$!
r1=0
r2=0
wait "$one" || r1=$?
wait "$two" || r2=$?
cat "$fixture/one.log" "$fixture/two.log"
printf 'Session exit codes: %s, %s\n' "$r1" "$r2"
[[ "$r1" == 0 && "$r2" == 0 ]]
test ! -e "$roots/one/write-proof"
test "$(cat "$roots/two/write-proof")" = specimen

# Moving a folder and replacing its original path cannot silently authorize
# the replacement. Reissue only after the new path is chosen by the owner.
mv "$roots/one" "$roots/relocated"
mkdir "$roots/one"
printf 'replacement\n' > "$roots/one/probe.txt"
replacement_status=0
"$binary" check "$roots/one/probe.txt" "$roots/two/probe.txt" REPLACEMENT "$port" "$one_identity" ro \
    < "$fixture/one.bookmark" || replacement_status=$?
if [[ "$replacement_status" != 5 ]]; then
    printf 'Unexpected replacement-folder test exit code: %s\n' "$replacement_status" >&2
    exit 1
fi
test ! -e "$roots/one/write-proof"
"$fixture/bookmarker" bookmark "$roots/relocated" > "$fixture/relocated.transfer"
"$binary" mint "$roots/relocated" "$one_identity" ro < "$fixture/relocated.transfer" > "$fixture/relocated.bookmark"
"$binary" check "$roots/relocated/probe.txt" "$roots/two/probe.txt" REISSUED "$port" "$one_identity" ro < "$fixture/relocated.bookmark"
