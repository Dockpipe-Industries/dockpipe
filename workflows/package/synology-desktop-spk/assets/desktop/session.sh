#!/bin/sh
# Selkies owns the session and its process group. Keep one Dockpipe window alive;
# closing it reopens it, with a one-second pause to bound a failed launch loop.
set -u
export XDG_CURRENT_DESKTOP=Openbox
case ${XDG_CONFIG_HOME:-} in
    /*) ;;
    *) export XDG_CONFIG_HOME="$HOME/.config" ;;
esac

stopping=false
application=
pause=
openbox --config-file /etc/dockpipe/openbox.xml &
window_manager=$!

shutdown() {
    stopping=true
    for child in "$application" "$pause" "$window_manager"; do
        if [ -n "$child" ]; then
            kill "$child" 2>/dev/null || true
        fi
    done
}
trap shutdown HUP INT TERM

# Bare Openbox does not process XDG autostart. Resume the GUI's default
# pairing once per session, never on window reopen. Let the packaged CLI
# validate the entire registration and own the worker lock. Never run Exec.
for registration in "$XDG_CONFIG_HOME"/autostart/com.dockpipe.remote.worker.????????????.desktop; do
    if [ ! -f "$registration" ] || [ -L "$registration" ]; then
        continue
    fi

    # Read only the bounded fingerprint header, even for a malformed file.
    digest=$(
        head -c 128 "$registration" |
            sed -n '1s/^# Dockpipe executable sha256: \([0-9a-f]\{64\}\)$/\1/p'
    )
    if [ -z "$digest" ]; then
        echo 'Invalid worker registration. Review the work service in Dockpipe.' >&2
        continue
    fi

    dockpipe remote service-worker-desktop --request "$registration" --expected-digest "$digest" &
done

while [ "$stopping" = false ]; do
    dockpipe-launcher --start-home &
    application=$!
    if [ "$stopping" = true ]; then
        kill "$application" 2>/dev/null || true
    fi
    wait "$application" || true
    application=
    if [ "$stopping" = true ]; then
        break
    fi
    sleep 1 &
    pause=$!
    wait "$pause" || true
    pause=
done
shutdown
wait "$window_manager" 2>/dev/null || true
