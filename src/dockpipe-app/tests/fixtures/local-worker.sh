#!/bin/sh
cd "$(dirname "$0")" || exit 1

case "$2" in
    pairing-open)
        exit 0
        ;;
    pair)
        echo '{"node":"local","status":"pending","code":"sample"}'
        if [ -f rotate ]; then
            while [ ! -f checking ]; do
                sleep 0.05
            done
            echo '{"node":"local","status":"pending","code":"updated"}'
            touch changed
        fi

        while [ ! -f approved ]; do
            sleep 0.05
        done
        ;;
    pairings)
        code=sample
        if [ -f mismatch ]; then
            code=different
        elif [ -f changed ]; then
            code=updated
        elif [ -f rotate ]; then
            touch checking
            while [ ! -f changed ]; do
                sleep 0.05
            done
            sleep 0.15
        fi
        printf '[{"node":"local","status":"pending","code":"%s"}]\n' "$code"
        ;;
    approve)
        expected=sample
        if [ -f rotate ]; then
            expected=updated
        fi
        test "$4" = "$expected" || exit 1
        touch approved
        sleep 0.15
        ;;
    enable-local-worker)
        test -f approved || exit 1
        touch enabled
        ;;
    service)
        test -f enabled || exit 1
        touch installed
        ;;
    *)
        exit 1
        ;;
esac
